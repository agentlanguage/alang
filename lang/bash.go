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
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	bashTimeout = 2 * time.Minute
	bashMaxOut  = 32 << 10 // output beyond this keeps only its head and tail
)

// bashTool returns the bash tool: bash(command, timeout=) runs command
// with `bash -c` in cwd and returns its combined stdout and stderr. A
// non-zero exit status or a timeout is reported in the output rather than
// as an error, so an agent can react to it. bash.copy(cwd=, timeout=)
// returns a reconfigured copy.
//
// Unlike fs(), bash is not confined to a directory: an agent given bash
// can run any command the user could.
func bashTool(cwd string, timeout time.Duration) *Tool {
	t := nativeTool("bash", "Run a shell command with bash -c and return its combined stdout and stderr. "+
		"Commands run non-interactively (no stdin) in "+bashDirDesc(cwd)+".", []ToolParam{
		{Name: "command", Type: "string", Description: "the command line to run", Required: true},
		{Name: "timeout", Type: "number", Description: fmt.Sprintf("seconds before the command is killed (default %v)", timeout.Seconds())},
	}, func(ctx context.Context, args *Dict) (Value, error) {
		limit := timeout
		switch v := args.m["timeout"].(type) {
		case nil:
		case int64:
			limit = time.Duration(v) * time.Second
		case float64:
			limit = time.Duration(v * float64(time.Second))
		default:
			return nil, fmt.Errorf("timeout must be a number of seconds")
		}
		return runBash(ctx, cwd, strArg(args, "command"), limit)
	})
	t.Effect = EffectEdit
	t.copyWith = func(kw *Dict) (Value, error) {
		dir, limit := cwd, timeout
		if kw != nil {
			for _, k := range kw.keys {
				switch v := kw.m[k]; k {
				case "cwd":
					dir = Str(v)
					if info, err := os.Stat(dir); err != nil {
						return nil, err
					} else if !info.IsDir() {
						return nil, fmt.Errorf("bash: %s is not a directory", dir)
					}
				case "timeout":
					switch v := v.(type) {
					case int64:
						limit = time.Duration(v) * time.Second
					case float64:
						limit = time.Duration(v * float64(time.Second))
					default:
						return nil, fmt.Errorf("bash: timeout must be a number of seconds")
					}
				default:
					return nil, fmt.Errorf("bash.copy() has no option %s", k)
				}
			}
		}
		return bashTool(dir, limit), nil
	}
	return t
}

func bashDirDesc(cwd string) string {
	if cwd == "" {
		return "the current directory"
	}
	return cwd
}

func runBash(ctx context.Context, cwd, command string, timeout time.Duration) (Value, error) {
	if strings.TrimSpace(command) == "" {
		return nil, fmt.Errorf("bash: empty command")
	}
	if timeout <= 0 {
		timeout = bashTimeout
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "bash", "-c", command)
	cmd.Dir = cwd
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	killGroup(cmd)
	cmd.WaitDelay = 2 * time.Second // don't hang on pipes held by orphans
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err() // the caller was cancelled; not the command's fault
	}
	s := clipOutput(out.String())
	var exit *exec.ExitError
	switch {
	case errors.Is(tctx.Err(), context.DeadlineExceeded):
		s += fmt.Sprintf("\n[killed: timed out after %v]", timeout)
	case errors.As(err, &exit):
		s += fmt.Sprintf("\n[exit status %d]", exit.ExitCode())
	case err != nil:
		return nil, fmt.Errorf("bash: %w", err)
	}
	return s, nil
}

func clipOutput(s string) string {
	if len(s) <= bashMaxOut {
		return s
	}
	half := bashMaxOut / 2
	return s[:half] + fmt.Sprintf("\n... [%d bytes omitted] ...\n", len(s)-2*half) + s[len(s)-half:]
}
