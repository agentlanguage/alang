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
	"crypto/rand"
	"encoding/json"
	"fmt"

	"github.com/agentlanguage/alang/internal/llm"
)

// Tool effects say whether a tool can change the world, so that an agent
// can ask before calling it. Tools written in alang have no effect unless
// they declare one with @tool(effect=...): the program's own code is
// trusted.
const (
	EffectRead = "read" // only looks: fs read tools, read-only MCP tools
	EffectEdit = "edit" // can change things: fs writes, bash, other MCP tools
)

// Permission modes, set with agent(permissions=...).
const (
	PermAsk    = "ask"    // ask before edit calls (default)
	PermBypass = "bypass" // allow everything; needs Interp.AllowBypass
)

// runKey holds the number of the agent run a tool call belongs to, so that
// permission events can be traced with it.
type runKey struct{}

// EventPermission is traced when a tool call needed approval. Output is
// "allowed" or "denied: reason"; IsError is set when it was denied.
const EventPermission llm.EventKind = "permission"

// newUUID returns a random (version 4) UUID, such as
// "3f2b8c1e-9a4d-4e7f-b6a0-1c2d3e4f5a6b".
func newUUID() string {
	var b [16]byte
	rand.Read(b[:])         // never fails
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 9562 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func validPermissions(in *Interp, mode string) error {
	switch mode {
	case PermAsk:
		return nil
	case PermBypass:
		if !in.AllowBypass {
			return fmt.Errorf(`permissions="bypass" is not allowed; run alang with --allow-bypass`)
		}
		return nil
	}
	return fmt.Errorf("permissions must be %q or %q, got %q", PermAsk, PermBypass, mode)
}

// needsApproval reports whether a tool with the given effect needs
// approval under mode.
func needsApproval(mode, effect string) bool {
	return effect == EffectEdit && mode != PermBypass
}

// guard wraps a tool's run function with the agent's permission check. A
// denied call is reported to the model as a failed tool call, with the
// reason, so it can adapt.
func (a *Agent) guard(t *Tool, run func(context.Context, json.RawMessage) (string, error)) func(context.Context, json.RawMessage) (string, error) {
	if !needsApproval(a.Permissions, t.Effect) {
		return run
	}
	return func(ctx context.Context, input json.RawMessage) (string, error) {
		args, err := decodeArgs(input)
		if err != nil {
			return "", err
		}
		req := DictOf(
			"id", newUUID(),
			"agent", a.Name,
			"tool", t.Name,
			"effect", t.Effect,
			"input", args,
		)
		allowed, reason, err := a.approve(ctx, req)
		if err != nil {
			return "", fmt.Errorf("approving %s: %w", t.Name, err)
		}
		if a.in.Trace != nil {
			out := "allowed"
			if !allowed {
				out = "denied: " + reason
			}
			run, _ := ctx.Value(runKey{}).(int64)
			a.in.Trace(Event{Agent: a.Name, Run: run, PermissionID: Str(req.m["id"]), Event: llm.Event{Kind: EventPermission, Tool: t.Name, Input: string(input), Output: out, IsError: !allowed}})
		}
		if !allowed {
			return "", fmt.Errorf("permission denied: %s", reason)
		}
		return run(ctx, input)
	}
}

// approve asks the agent's approver, or else the host's (the terminal in
// the CLI). With neither, the call is denied.
func (a *Agent) approve(ctx context.Context, req *Dict) (bool, string, error) {
	var v Value
	var err error
	switch {
	case a.Approver != nil:
		v, err = a.Approver.(Callable).Call(ctx, []Value{req}, nil)
	case a.in.Approve != nil:
		v, err = a.in.Approve(ctx, req)
	default:
		return false, "no one is available to approve it", nil
	}
	if err != nil {
		return false, "", err
	}
	return decision(v)
}

// decision reads an approver's answer: True or False, or a dict
// {"allow": bool, "message": str}. The message is the reason given to the
// model when the call is denied.
func decision(v Value) (bool, string, error) {
	switch v := v.(type) {
	case bool:
		if v {
			return true, "", nil
		}
		return false, "the user did not allow it", nil
	case *Dict:
		allow, ok := v.m["allow"].(bool)
		if !ok {
			return false, "", fmt.Errorf(`an approver's dict needs "allow": True or False`)
		}
		msg, _ := v.m["message"].(string)
		if !allow && msg == "" {
			msg = "the user did not allow it"
		}
		return allow, msg, nil
	}
	return false, "", fmt.Errorf("an approver must return True, False or a dict, got %s", typeName(v))
}
