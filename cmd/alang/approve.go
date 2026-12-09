// Copyright 2026 The Alang Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"golang.org/x/term"

	"github.com/agentlanguage/alang/lang"
)

// terminalApprover asks on the terminal before an agent makes a tool call
// that needs approval (see agent permissions). Requests from concurrent
// agents are asked one at a time. "a" (always) allows that tool for the
// rest of the run. Without a terminal, requests are denied.
func terminalApprover() func(ctx context.Context, req *lang.Dict) (lang.Value, error) {
	var mu sync.Mutex
	always := map[string]bool{} // agent + "\x00" + tool
	tty := term.IsTerminal(int(os.Stdin.Fd()))
	return func(ctx context.Context, req *lang.Dict) (lang.Value, error) {
		get := func(k string) lang.Value { v, _ := req.Get(k); return v }
		agent, tool := lang.Str(get("agent")), lang.Str(get("tool"))
		key := agent + "\x00" + tool
		mu.Lock()
		defer mu.Unlock()
		if always[key] {
			return true, nil
		}
		if !tty {
			return lang.DictOf("allow", false, "message", "there is no terminal to ask for approval"), nil
		}
		var input strings.Builder
		enc := json.NewEncoder(&input)
		enc.SetEscapeHTML(false) // show && and <, not \u0026 and \u003c
		enc.Encode(lang.ToJSON(get("input")))
		fmt.Fprintf(os.Stderr, "\n%s wants to use %s (%s):\n  %s\nAllow? [y]es, [n]o, [a]lways for %s: ",
			agent, tool, lang.Str(get("effect")), clip(input.String(), 400), tool)
		answer := make(chan string, 1)
		go func() {
			line, _ := lang.ReadLine()
			answer <- strings.ToLower(strings.TrimSpace(line))
		}()
		select {
		case <-ctx.Done():
			fmt.Fprintln(os.Stderr)
			return false, nil
		case a := <-answer:
			switch a {
			case "y", "yes":
				return true, nil
			case "a", "always":
				always[key] = true
				return true, nil
			}
			return false, nil
		}
	}
}
