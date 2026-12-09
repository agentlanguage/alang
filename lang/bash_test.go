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

package lang

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/agentlanguage/alang/internal/llm"
)

func TestBash(t *testing.T) {
	dir := t.TempDir()
	in := New(nil)
	in.Globals.Set("dir", dir)
	for src, want := range map[string]string{
		`bash("echo hi; echo err >&2")`:             "hi\nerr\n",
		`bash(command="exit 3")`:                    "\n[exit status 3]",
		`bash("printf ok; false")`:                  "ok\n[exit status 1]",
		`bash("sleep 5", timeout=0.1)`:              "\n[killed: timed out after 100ms]",
		`bash.copy(timeout=0.1)("sleep 5")`:         "\n[killed: timed out after 100ms]",
		`bash.copy(cwd=dir)("touch a; ls")`:         "a\n",
		`bash("cat")`:                               "", // no stdin
		`len(bash("yes | head -c 100000")) < 40000`: "", // clipped
		`type(bash)`:                                "tool",
	} {
		v := eval(t, in, src)
		if s, ok := v.(string); (ok && s != want) || (!ok && v != true) {
			t.Errorf("%s = %q, want %q", src, Repr(v), want)
		}
	}
	for src, want := range map[string]string{
		`bash("")`:                     "empty command",
		`bash.copy(cwd=dir + "/nope")`: "no such file",
		`bash.copy(shell="zsh")`:       "no option shell",
		`bash.copy("x")`:               "keyword arguments",
	} {
		if _, err := in.Eval(context.Background(), src); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", src, err, want)
		}
	}

	// background children are killed with the command
	start := time.Now()
	eval(t, in, `bash("sleep 30 & sleep 30", timeout=0.2)`)
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("timed-out command took %v", d)
	}
	// cancelling the caller is an error, not output
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := in.Eval(ctx, `bash("sleep 5")`); err == nil {
		t.Error("expected cancellation error")
	}
}

func TestBashAgent(t *testing.T) {
	var log []llm.Request
	var mu sync.Mutex
	in := New(fakeLLM(&log, &mu))
	eval(t, in, `
ops = agent(tools=[bash, fs(".")], approver=lambda req: True)
`)
	if v := eval(t, in, `ops('call bash {"command": "echo $((6 * 7))"}')`); v != "tool said: 42\n" {
		t.Errorf("bash via agent: %q", v)
	}
	if names := []string{log[0].Tools[0].Name, log[0].Tools[1].Name}; names[0] != "bash" || names[1] != "read_file" {
		t.Errorf("tools = %v", names)
	}
}
