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
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/agentlanguage/alang/internal/llm"
)

func TestPermissions(t *testing.T) {
	var log []llm.Request
	var mu sync.Mutex
	dir := t.TempDir()
	in := New(fakeLLM(&log, &mu))
	in.Globals.Set("dir", dir)
	var events []Event
	in.Trace = func(e Event) {
		if e.Kind == EventPermission {
			events = append(events, e)
		}
	}
	eval(t, in, `
@tool
def note(text: str) -> str:
    "Takes a note."
    return "noted " + text

@tool(effect="edit")
def post(message: str) -> str:
    "Posts a message."
    return "posted " + message

poster = agent(tools=[post])

files = fs(dir, write=True)
seen = []

def cautious(req):
    if "rm " in req.input.command:
        return {"allow": False, "message": "No deleting files."}
    return True

nobody = agent(tools=[files, bash, note])
careful = agent(tools=[bash], approver=cautious)
grumpy = agent(tools=[bash], approver=lambda req: False)
copied = careful.copy(name="copied")
`)
	write := `call write_file {"path": "a.txt", "content": "hi"}`
	for _, tt := range []struct{ src, want string }{
		// reads and the program's own tools never ask
		{`nobody('call list_dir {}')`, "tool said: "},
		{`nobody('call note {"text": "x"}')`, "tool said: noted x"},
		// with no approver, calls that need approval are denied
		{`nobody('` + write + `')`, "permission denied: no one is available to approve it"},
		{`nobody('call bash {"command": "echo hi"}')`, "permission denied: no one is available"},
		// an approver decides, and its message reaches the model
		{`careful('call bash {"command": "echo ok"}')`, "tool said: ok"},
		{`careful('call bash {"command": "rm -rf /tmp/x"}')`, "permission denied: No deleting files."},
		{`grumpy('call bash {"command": "echo hi"}')`, "permission denied: the user did not allow it"},
		{`copied('call bash {"command": "rm x"}')`, "No deleting files."},
		{`[careful.permissions, grumpy.approver != None]`, `["ask", True]`},
		// your own tools ask when they declare an effect
		{`poster('call post {"message": "hi"}')`, "permission denied: no one is available"},
		{`poster.copy(approver=lambda r: True)('call post {"message": "hi"}')`, "tool said: posted hi"},
		{`[note.effect, post.effect, files.write_file.effect, bash.effect]`, `[None, "edit", "edit", "edit"]`},
	} {
		if got := Repr(eval(t, in, tt.src)); !strings.Contains(got, tt.want) {
			t.Errorf("%s = %s, want %q", tt.src, got, tt.want)
		}
	}
	if len(events) == 0 || events[0].Tool != "write_file" || !events[0].IsError || events[0].Run == 0 {
		t.Errorf("permission events = %+v", events)
	}

	// the host's approver gets the request when the agent has none
	var req *Dict
	in.Approve = func(_ context.Context, r *Dict) (Value, error) {
		req = r
		return true, nil
	}
	if v := eval(t, in, `nobody('call bash {"command": "echo host"}')`); v != "tool said: host\n" {
		t.Errorf("host approver: %v", v)
	}
	if got := Repr(req); !strings.Contains(got, `"agent": "nobody", "tool": "bash", "effect": "edit", "input": {"command": "echo host"}`) {
		t.Errorf("request = %s", got)
	}

	// every request has its own UUID, which its trace event carries too
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	ids := map[string]bool{}
	for range 3 {
		eval(t, in, `nobody('call bash {"command": "true"}')`)
		id := Str(req.m["id"])
		if !uuid.MatchString(id) || ids[id] {
			t.Errorf("id %q is not a new UUID", id)
		}
		ids[id] = true
		if last := events[len(events)-1]; last.PermissionID != id {
			t.Errorf("event id = %q, want %q", last.PermissionID, id)
		}
	}

	for src, msg := range map[string]string{
		`agent(permissions="bypass")`:      "--allow-bypass",
		`agent(permissions="yolo")`:        `permissions must be "ask" or "bypass"`,
		`agent(approver="yes")`:            "approver must be a function",
		`tool(lambda x: x, effect="nuke")`: `effect must be "read" or "edit"`,
	} {
		if _, err := in.Eval(context.Background(), src); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: err = %v, want %q", src, err, msg)
		}
	}

	// a failing approver denies the call; the model sees why
	if v := Str(eval(t, in, `agent(tools=[bash], approver=lambda req: "y")('call bash {"command": "true"}')`)); !strings.Contains(v, "must return True, False or a dict") {
		t.Errorf("bad approver: %v", v)
	}

	in.AllowBypass = true
	if v := eval(t, in, `agent(tools=[bash], permissions="bypass")('call bash {"command": "echo free"}')`); v != "tool said: free\n" {
		t.Errorf("bypass: %v", v)
	}
}
