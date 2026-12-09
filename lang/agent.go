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
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/agentlanguage/alang/internal/llm"
)

// ---- tools ----

// ToolParam describes one tool parameter.
type ToolParam struct {
	Name        string
	Type        string // JSON schema type
	Description string
	Required    bool
}

// Tool is a callable with a name, description and input schema that
// agents can invoke. Tools are also directly callable from alang.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Fn          Callable
	Effect      string                        // "", or EffectRead, EffectEdit, ... (permission.go)
	copyWith    func(kw *Dict) (Value, error) // configures a copy, as t.copy(...)
}

func (t *Tool) String() string { return fmt.Sprintf("<tool %s>", t.Name) }

func (t *Tool) Call(ctx context.Context, args []Value, kw *Dict) (Value, error) {
	return t.Fn.Call(ctx, args, kw)
}

func (t *Tool) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return t.Name, true
	case "description":
		return t.Description, true
	case "schema":
		return FromJSON(roundTrip(t.Schema)), true
	case "effect":
		if t.Effect == "" {
			return nil, true
		}
		return t.Effect, true
	case "copy":
		if t.copyWith != nil {
			return &Builtin{Name: t.Name + ".copy", Fn: func(_ context.Context, args []Value, kw *Dict) (Value, error) {
				if len(args) > 0 {
					return nil, fmt.Errorf("%s.copy() takes keyword arguments", t.Name)
				}
				return t.copyWith(kw)
			}}, true
		}
	}
	return nil, false
}

func roundTrip(v any) any {
	b, _ := json.Marshal(v)
	var out any
	_ = json.Unmarshal(b, &out)
	return out
}

var annotTypes = map[string]string{
	"str": "string", "string": "string", "int": "integer", "integer": "integer",
	"float": "number", "number": "number", "bool": "boolean", "boolean": "boolean",
	"list": "array", "array": "array", "dict": "object", "object": "object",
}

// toolFromFunction derives a tool schema from a function's parameters,
// annotations and docstring. Google-style "Args:" sections in the
// docstring provide parameter descriptions.
func toolFromFunction(fn *Function, name, desc string) (*Tool, error) {
	if name == "" {
		name = fn.Name
	}
	doc, paramDocs := parseDocstring(fn.Doc)
	if desc == "" {
		desc = doc
	}
	props := map[string]any{}
	var required []string
	for _, p := range fn.Params {
		if p.Star {
			continue
		}
		prop := map[string]any{}
		if p.Doc != "" {
			prop["type"] = "string"
			prop["description"] = p.Doc
		} else if t, ok := annotTypes[p.Type]; ok {
			prop["type"] = t
			if t == "array" {
				prop["items"] = map[string]any{}
			}
		} else if p.Type != "" && p.Type != "any" {
			return nil, fmt.Errorf("tool %s: parameter %q has unknown type %q", name, p.Name, p.Type)
		}
		if d, ok := paramDocs[p.Name]; ok {
			prop["description"] = d
		}
		props[p.Name] = prop
		if p.Default == nil {
			required = append(required, p.Name)
		}
	}
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	return &Tool{Name: sanitizeToolName(name), Description: desc, Schema: schema, Fn: fn}, nil
}

var argLine = regexp.MustCompile(`^\s*(\*?\w+)\s*(?:\([^)]*\))?\s*:\s*(.+)$`)

func parseDocstring(doc string) (string, map[string]string) {
	params := map[string]string{}
	var desc []string
	inArgs := false
	for _, ln := range strings.Split(doc, "\n") {
		t := strings.TrimSpace(ln)
		switch {
		case t == "Args:" || t == "Arguments:" || t == "Parameters:":
			inArgs = true
		case inArgs && (t == "Returns:" || t == "Raises:"):
			inArgs = false
		case inArgs:
			if m := argLine.FindStringSubmatch(ln); m != nil {
				params[m[1]] = strings.TrimSpace(m[2])
			}
		default:
			desc = append(desc, ln)
		}
	}
	return strings.TrimSpace(strings.Join(desc, "\n")), params
}

var badToolChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

func sanitizeToolName(s string) string {
	s = badToolChars.ReplaceAllString(s, "_")
	if s == "" {
		s = "tool"
	}
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// collectTools flattens tool-like values into model tools.
// collectTools turns v (a tool, toolset, function, agent, swarm or a list
// of them) into model tools. With an agent, tool calls are checked against
// its permissions; without one, the tools are only validated.
func (in *Interp) collectTools(v Value, out *[]llm.Tool, seen map[string]bool, a *Agent) error {
	add := func(t llm.Tool) error {
		if seen[t.Name] {
			return fmt.Errorf("duplicate tool name %q", t.Name)
		}
		seen[t.Name] = true
		*out = append(*out, t)
		return nil
	}
	switch v := v.(type) {
	case nil:
		return nil
	case *List:
		for _, e := range v.Elems {
			if err := in.collectTools(e, out, seen, a); err != nil {
				return err
			}
		}
		return nil
	case interface{ toolList() []*Tool }: // toolsets and MCP servers
		for _, t := range v.toolList() {
			if err := in.collectTools(t, out, seen, a); err != nil {
				return err
			}
		}
		return nil
	case *Tool:
		t := v
		run := func(ctx context.Context, input json.RawMessage) (string, error) {
			kw, err := decodeArgs(input)
			if err != nil {
				return "", err
			}
			res, err := t.Fn.Call(ctx, nil, kw)
			if err != nil {
				return "", err
			}
			return toolOutput(res), nil
		}
		if a != nil {
			run = a.guard(t, run)
		}
		return add(llm.Tool{Name: t.Name, Description: t.Description, Schema: t.Schema, Run: run})
	case *Function:
		t, err := toolFromFunction(v, "", "")
		if err != nil {
			return err
		}
		return in.collectTools(t, out, seen, a)
	case *Agent, *Swarm:
		name, desc := "", ""
		if a, ok := v.(*Agent); ok {
			name, desc = a.Name, a.Description
		} else {
			s := v.(*Swarm)
			name, desc = s.Name, s.Description
		}
		if desc == "" {
			desc = fmt.Sprintf("Delegate a task to %s.", name)
		}
		c := v.(Callable)
		return add(llm.Tool{
			Name:        sanitizeToolName(name),
			Description: desc + " Give it a complete, self-contained task; it does not see this conversation.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"task": map[string]any{"type": "string", "description": "The task, with all needed context."},
			}, "required": []string{"task"}},
			Run: func(ctx context.Context, input json.RawMessage) (string, error) {
				var args struct{ Task string }
				if err := json.Unmarshal(input, &args); err != nil {
					return "", err
				}
				res, err := c.Call(ctx, []Value{args.Task}, nil)
				if err != nil {
					return "", err
				}
				return toolOutput(res), nil
			}})
	case *Builtin:
		return fmt.Errorf("builtin %s cannot be used as a tool; wrap it in a def with typed parameters", v.Name)
	}
	return fmt.Errorf("%s cannot be used as a tool", typeName(v))
}

func decodeArgs(input json.RawMessage) (*Dict, error) {
	v, err := ParseJSON(string(input))
	if err != nil {
		return nil, err
	}
	if v == nil {
		return NewDict(), nil
	}
	d, ok := v.(*Dict)
	if !ok {
		return nil, fmt.Errorf("tool input must be a JSON object")
	}
	return d, nil
}

func toolOutput(v Value) string {
	if s, ok := v.(string); ok {
		return s
	}
	if v == nil {
		return ""
	}
	s, err := orderedJSON(v, false)
	if err != nil {
		return Str(v)
	}
	return s
}

// ---- agents ----

// Agent is an LLM with instructions and tools. Calling an agent runs it
// on a fresh conversation; agent.chat() keeps history between calls.
type Agent struct {
	in           *Interp
	Name         string
	Description  string
	Model        string
	Instructions Value // string or callable producing a string
	Tools        Value
	MaxTurns     int
	MaxTokens    int64
	Effort       string
	Permissions  string // PermAsk or PermBypass
	Approver     Value  // callable deciding permission requests, or nil

	named atomic.Bool // set once Name is given or inferred
	mu    sync.Mutex
	state any
	turns []llm.Turn
}

func (a *Agent) String() string { return fmt.Sprintf("<agent %s>", a.Name) }

// autoNamer is implemented by values that take the name of the variable
// they are first assigned to, when they weren't given one: after
// `researcher = agent(...)`, the agent is named "researcher".
type autoNamer interface {
	autoName(name string)
}

func (a *Agent) autoName(name string) {
	if a.named.CompareAndSwap(false, true) {
		a.Name = name
	}
}

func (s *Swarm) autoName(name string) {
	if s.named.CompareAndSwap(false, true) {
		s.Name = name
	}
}

var agentFields = map[string]bool{
	"name": true, "description": true, "model": true, "instructions": true, "tools": true,
	"max_turns": true, "max_tokens": true, "effort": true, "permissions": true, "approver": true,
}

// runs numbers agent runs for Event.Run.
var runs atomic.Int64

func (in *Interp) newAgent(kw *Dict, base *Agent) (*Agent, error) {
	a := &Agent{in: in, Name: "agent", Model: in.Model, MaxTurns: 20, MaxTokens: 16000, Permissions: PermAsk}
	if base != nil {
		a = &Agent{in: in, Name: base.Name, Description: base.Description, Model: base.Model,
			Instructions: base.Instructions, Tools: base.Tools, MaxTurns: base.MaxTurns, MaxTokens: base.MaxTokens, Effort: base.Effort,
			Permissions: base.Permissions, Approver: base.Approver}
	}
	if kw == nil {
		return a, nil
	}
	for _, k := range kw.keys {
		v := kw.m[k]
		if !agentFields[k] {
			return nil, fmt.Errorf("agent: unknown field %q", k)
		}
		var err error
		switch k {
		case "name":
			a.Name, err = asString(v, k)
			a.named.Store(true)
		case "description":
			a.Description, err = asString(v, k)
		case "model":
			a.Model, err = asString(v, k)
		case "effort":
			a.Effort, err = asString(v, k)
		case "instructions":
			a.Instructions = v
		case "tools":
			a.Tools = v
		case "max_turns":
			var n int64
			n, err = asInt(v, k)
			a.MaxTurns = int(n)
		case "max_tokens":
			a.MaxTokens, err = asInt(v, k)
		case "permissions":
			if a.Permissions, err = asString(v, k); err == nil {
				err = validPermissions(in, a.Permissions)
			}
		case "approver":
			if _, ok := v.(Callable); v != nil && !ok {
				err = fmt.Errorf("approver must be a function, got %s", typeName(v))
			}
			a.Approver = v
		}
		if err != nil {
			return nil, fmt.Errorf("agent: %v", err)
		}
	}
	// validate tools early so mistakes surface at definition time
	var tools []llm.Tool
	if err := in.collectTools(a.Tools, &tools, map[string]bool{}, nil); err != nil {
		return nil, fmt.Errorf("agent %s: %v", a.Name, err)
	}
	return a, nil
}

func asString(v Value, field string) (string, error) {
	s, ok := v.(string)
	if !ok {
		return "", fmt.Errorf("%s must be a str, got %s", field, typeName(v))
	}
	return s, nil
}

func asInt(v Value, field string) (int64, error) {
	n, ok := v.(int64)
	if !ok {
		return 0, fmt.Errorf("%s must be an int, got %s", field, typeName(v))
	}
	return n, nil
}

// TODO: agent and swarm cancellation. Today a run stops only when its
// context does, through a spawned future's .cancel(), race, await's
// timeout, or a failing sibling in a parallel or distribute swarm. Add a
// timeout setting for agents and swarms, decide what .chat() history keeps
// when a turn is cancelled midway, and let a swarm cancel one member or
// subtask without failing the whole run.
func (a *Agent) Call(ctx context.Context, args []Value, kw *Dict) (Value, error) {
	prompt, err := promptOf(args, kw)
	if err != nil {
		return nil, fmt.Errorf("%s: %v", a.Name, err)
	}
	res, err := a.run(ctx, prompt, nil)
	if err != nil {
		return nil, err
	}
	return res.Text, nil
}

// promptOf turns call arguments into a prompt. Keyword arguments are
// appended as labeled context sections.
func promptOf(args []Value, kw *Dict) (string, error) {
	var parts []string
	for _, a := range args {
		parts = append(parts, Str(a))
	}
	if kw != nil {
		for _, k := range kw.keys {
			parts = append(parts, fmt.Sprintf("<%s>\n%s\n</%s>", k, Str(kw.m[k]), k))
		}
	}
	if len(parts) == 0 {
		return "", fmt.Errorf("expected a prompt")
	}
	return strings.Join(parts, "\n\n"), nil
}

func (a *Agent) run(ctx context.Context, prompt string, state any) (*llm.Result, error) {
	in := a.in
	if in.LLM == nil {
		return nil, fmt.Errorf("no model provider configured")
	}
	system, err := a.renderInstructions(ctx, prompt)
	if err != nil {
		return nil, err
	}
	var tools []llm.Tool
	if err := in.collectTools(a.Tools, &tools, map[string]bool{}, a); err != nil {
		return nil, fmt.Errorf("agent %s: %v", a.Name, err)
	}
	req := llm.Request{
		Model: a.Model, System: system, Prompt: prompt, Tools: tools,
		MaxTokens: a.MaxTokens, MaxTurns: a.MaxTurns, Effort: a.Effort, State: state,
	}
	if in.Trace != nil {
		name, run := a.Name, runs.Add(1)
		ctx = context.WithValue(ctx, runKey{}, run)
		req.OnEvent = func(e llm.Event) { in.Trace(Event{Agent: name, Run: run, Event: e}) }
		req.OnEvent(llm.Event{Kind: llm.EventStart, Input: prompt})
	}
	res, err := in.LLM.Run(ctx, req)
	if err != nil {
		if req.OnEvent != nil {
			req.OnEvent(llm.Event{Kind: llm.EventDone, Output: err.Error(), IsError: true})
		}
		return nil, fmt.Errorf("agent %s: %w", a.Name, err)
	}
	if req.OnEvent != nil {
		req.OnEvent(llm.Event{Kind: llm.EventDone, Output: res.Text})
	}
	return res, nil
}

// renderInstructions evaluates the instructions, which become the system
// prompt. Callable instructions are re-rendered on every run (with the
// prompt if it takes an argument), which keeps context templates fresh.
func (a *Agent) renderInstructions(ctx context.Context, prompt string) (string, error) {
	switch s := a.Instructions.(type) {
	case nil:
		return "", nil
	case string:
		return s, nil
	case Callable:
		var args []Value
		if fn, ok := s.(*Function); ok && len(fn.Params) > 0 && fn.Params[0].Default == nil {
			args = []Value{prompt}
		}
		v, err := s.Call(ctx, args, nil)
		if err != nil {
			return "", fmt.Errorf("agent %s: rendering instructions: %w", a.Name, err)
		}
		return Str(v), nil
	}
	return Str(a.Instructions), nil
}

func (a *Agent) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return a.Name, true
	case "description":
		return a.Description, true
	case "model":
		return a.Model, true
	case "instructions":
		return a.Instructions, true
	case "tools":
		if a.Tools == nil {
			return NewList(), true
		}
		return a.Tools, true
	case "max_turns":
		return int64(a.MaxTurns), true
	case "max_tokens":
		return a.MaxTokens, true
	case "effort":
		return a.Effort, true
	case "permissions":
		return a.Permissions, true
	case "approver":
		return a.Approver, true
	case "history":
		a.mu.Lock()
		defer a.mu.Unlock()
		out := make([]Value, len(a.turns))
		for i, t := range a.turns {
			out[i] = DictOf("role", t.Role, "content", t.Text)
		}
		return NewList(out...), true
	case "run":
		return &Builtin{Name: a.Name + ".run", Fn: a.Call}, true
	case "chat":
		return &Builtin{Name: a.Name + ".chat", Fn: func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
			prompt, err := promptOf(args, kw)
			if err != nil {
				return nil, fmt.Errorf("%s.chat: %v", a.Name, err)
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			res, err := a.run(ctx, prompt, a.state)
			if err != nil {
				return nil, err
			}
			a.state, a.turns = res.State, res.Transcript
			return res.Text, nil
		}}, true
	case "reset":
		return &Builtin{Name: a.Name + ".reset", Fn: func(context.Context, []Value, *Dict) (Value, error) {
			a.mu.Lock()
			a.state, a.turns = nil, nil
			a.mu.Unlock()
			return nil, nil
		}}, true
	case "copy":
		// functional update: returns a new agent with some fields replaced
		return &Builtin{Name: a.Name + ".copy", Fn: func(_ context.Context, args []Value, kw *Dict) (Value, error) {
			if len(args) > 0 {
				return nil, fmt.Errorf("copy() takes keyword arguments only")
			}
			return a.in.newAgent(kw, a)
		}}, true
	}
	return nil, false
}

// ---- swarms ----

// Swarm composes agents (or any callables) into a multi-agent system.
//
//	pipeline    each member's output is the next member's input
//	parallel    members run concurrently on the same input; results are
//	            returned as a dict, or passed to `combine`
//	distribute  `lead` splits the input into at most `max_agents`
//	            subtasks, which members run with at most
//	            `max_concurrency` at once, and `combine` (optional)
//	            writes one answer from their results
type Swarm struct {
	in             *Interp
	Name           string
	Description    string
	Mode           string
	Members        []Value
	Lead           Value
	Combine        Value // parallel, distribute: merges the results
	MaxAgents      int   // distribute: most subtasks the lead may hand out
	MaxConcurrency int   // parallel, distribute: most members running at once; 0 is no limit

	named atomic.Bool
}

func (s *Swarm) String() string { return fmt.Sprintf("<swarm %s (%s)>", s.Name, s.Mode) }

func (in *Interp) newSwarm(kw *Dict) (*Swarm, error) {
	s := &Swarm{in: in, Name: "swarm", Mode: "pipeline", MaxAgents: 10}
	if kw == nil {
		return nil, fmt.Errorf("swarm: expected agents=[...]")
	}
	for _, k := range kw.keys {
		v := kw.m[k]
		var err error
		switch k {
		case "name":
			s.Name, err = asString(v, k)
			s.named.Store(true)
		case "description":
			s.Description, err = asString(v, k)
		case "mode":
			s.Mode, err = asString(v, k)
		case "agents", "members":
			l, ok := v.(*List)
			if !ok {
				return nil, fmt.Errorf("swarm: %s must be a list", k)
			}
			s.Members = l.Elems
		case "lead":
			s.Lead = v
		case "combine":
			s.Combine = v
		case "max_agents", "max_concurrency":
			var n int64
			if n, err = asInt(v, k); err == nil && n < 1 {
				err = fmt.Errorf("%s must be at least 1", k)
			}
			if k == "max_agents" {
				s.MaxAgents = int(n)
			} else {
				s.MaxConcurrency = int(n)
			}
		default:
			return nil, fmt.Errorf("swarm: unknown field %q", k)
		}
		if err != nil {
			return nil, fmt.Errorf("swarm: %v", err)
		}
	}
	if !s.named.Load() {
		s.Name = s.Mode // until it is assigned to a variable
	}
	for i, m := range s.Members {
		if _, ok := m.(Callable); !ok {
			return nil, fmt.Errorf("swarm %s: member %d (%s) is not callable", s.Name, i, typeName(m))
		}
	}
	switch s.Mode {
	case "pipeline", "parallel":
	case "distribute":
		if _, ok := s.Lead.(Callable); s.Lead != nil && !ok {
			return nil, fmt.Errorf("swarm %s: lead must be an agent or a function", s.Name)
		}
	default:
		return nil, fmt.Errorf("swarm %s: unknown mode %q (pipeline, parallel, distribute)", s.Name, s.Mode)
	}
	if _, ok := kw.m["max_agents"]; ok && s.Mode != "distribute" {
		return nil, fmt.Errorf("swarm %s: max_agents only applies to distribute mode", s.Name)
	}
	if _, ok := kw.m["combine"]; ok && s.Mode != "parallel" && s.Mode != "distribute" {
		return nil, fmt.Errorf("swarm %s: combine only applies to parallel and distribute modes", s.Name)
	}
	if _, ok := s.Combine.(Callable); s.Combine != nil && !ok {
		return nil, fmt.Errorf("swarm %s: combine must be an agent or a function, got %s", s.Name, typeName(s.Combine))
	}
	if _, ok := kw.m["max_concurrency"]; ok && s.Mode != "parallel" && s.Mode != "distribute" {
		return nil, fmt.Errorf("swarm %s: max_concurrency only applies to parallel and distribute modes", s.Name)
	}
	if len(s.Members) == 0 {
		return nil, fmt.Errorf("swarm %s: no agents", s.Name)
	}
	return s, nil
}

func memberName(v Value, i int) string {
	switch v := v.(type) {
	case *Agent:
		return v.Name
	case *Swarm:
		return v.Name
	case *Function:
		if v.Name != "<lambda>" {
			return v.Name
		}
	case *Tool:
		return v.Name
	case *Builtin:
		return v.Name
	}
	return fmt.Sprintf("step%d", i+1)
}

func (s *Swarm) Call(ctx context.Context, args []Value, kw *Dict) (Value, error) {
	var input Value
	if len(args) == 1 && kw == nil {
		input = args[0]
	} else {
		p, err := promptOf(args, kw)
		if err != nil {
			return nil, fmt.Errorf("%s: %v", s.Name, err)
		}
		input = p
	}
	call := func(m Value, in Value) (Value, error) {
		return m.(Callable).Call(ctx, []Value{in}, nil)
	}
	switch s.Mode {
	case "pipeline":
		v := input
		for _, m := range s.Members {
			var err error
			if v, err = call(m, v); err != nil {
				return nil, err
			}
		}
		return v, nil
	case "parallel":
		results, err := s.runAll(ctx, len(s.Members), func(ctx context.Context, i int) (Value, error) {
			return s.Members[i].(Callable).Call(ctx, []Value{input}, nil)
		})
		if err != nil {
			return nil, err
		}
		d := NewDict()
		for i, m := range s.Members {
			name := memberName(m, i)
			if _, dup := d.m[name]; dup {
				name = fmt.Sprintf("%s_%d", name, i+1)
			}
			d.set(name, results[i])
		}
		if s.Combine == nil {
			return d, nil
		}
		switch s.Combine.(type) {
		case *Agent, *Swarm:
			var b strings.Builder
			fmt.Fprintf(&b, "Task:\n%s\n\nCombine these results from different agents into one answer.\n", Str(input))
			for _, k := range d.keys {
				fmt.Fprintf(&b, "\n<result from=%q>\n%s\n</result>\n", k, Str(d.m[k]))
			}
			return call(s.Combine, b.String())
		case Callable:
			return call(s.Combine, d)
		}
		return nil, fmt.Errorf("swarm %s: combine is not callable", s.Name)
	case "distribute":
		return s.distribute(ctx, input)
	}
	return nil, fmt.Errorf("swarm %s: unknown mode %q", s.Name, s.Mode)
}

// runAll calls fn(0) ... fn(n-1) concurrently, at most MaxConcurrency at
// a time. The first failure cancels the rest.
func (s *Swarm) runAll(ctx context.Context, n int, fn func(context.Context, int) (Value, error)) ([]Value, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	limit := s.MaxConcurrency
	if limit <= 0 || limit > n {
		limit = n
	}
	results := make([]Value, n)
	errs := make([]error, n)
	sem := make(chan struct{}, max(limit, 1))
	var wg sync.WaitGroup
	for i := range n {
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			errs[i] = ctx.Err()
			continue
		}
		wg.Go(func() {
			defer func() { <-sem }()
			results[i], errs[i] = fn(ctx, i)
			if errs[i] != nil {
				cancel() // one failure stops the siblings
			}
		})
	}
	wg.Wait()
	// report the root failure rather than a sibling's cancellation
	for _, err := range errs {
		if err != nil && !errors.Is(err, context.Canceled) {
			return nil, err
		}
	}
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}
	return results, nil
}

// subtask is a piece of a distribute swarm's input, for one member.
type subtask struct {
	member int
	task   string
}

func (s *Swarm) distribute(ctx context.Context, input Value) (Value, error) {
	names := make([]string, len(s.Members))
	for i, m := range s.Members {
		names[i] = memberName(m, i)
	}
	tasks, err := s.plan(ctx, input, names)
	if err != nil {
		return nil, err
	}
	if len(tasks) == 0 {
		// nothing to split: the first member takes the whole task
		tasks = []subtask{{0, Str(input)}}
	}
	outs, err := s.runAll(ctx, len(tasks), func(ctx context.Context, i int) (Value, error) {
		return s.Members[tasks[i].member].(Callable).Call(ctx, []Value{tasks[i].task}, nil)
	})
	if err != nil {
		return nil, err
	}
	results := make([]Value, len(tasks))
	for i, t := range tasks {
		d := NewDict()
		d.set("agent", names[t.member])
		d.set("task", t.task)
		d.set("output", outs[i])
		results[i] = d
	}
	switch c := s.Combine.(type) {
	case nil:
		return NewList(results...), nil
	case *Agent, *Swarm:
		var b strings.Builder
		fmt.Fprintf(&b, "Task:\n%s\n\nThe task was split into subtasks for different agents. Combine their results into one answer to the task.\n", Str(input))
		for i, t := range tasks {
			fmt.Fprintf(&b, "\n<result from=%q task=%q>\n%s\n</result>\n", names[t.member], t.task, Str(outs[i]))
		}
		return c.(Callable).Call(ctx, []Value{b.String()}, nil)
	default:
		return c.(Callable).Call(ctx, []Value{NewList(results...)}, nil)
	}
}

// plan asks the lead to split input into subtasks. An agent lead hands
// them out with an assign tool; a function lead returns them as a list
// of strings, or of dicts with "task" and "agent".
func (s *Swarm) plan(ctx context.Context, input Value, names []string) ([]subtask, error) {
	member := func(name string) (int, error) {
		if name == "" && len(names) == 1 {
			return 0, nil
		}
		for i, n := range names {
			if n == name {
				return i, nil
			}
		}
		return 0, fmt.Errorf("no agent named %q (agents: %s)", name, strings.Join(names, ", "))
	}
	lead, ok := s.Lead.(*Agent)
	if s.Lead != nil && !ok {
		v, err := s.Lead.(Callable).Call(ctx, []Value{input}, nil)
		if err != nil {
			return nil, err
		}
		l, ok := v.(*List)
		if !ok {
			return nil, fmt.Errorf("swarm %s: lead must return a list of subtasks, got %s", s.Name, typeName(v))
		}
		if len(l.Elems) > s.MaxAgents {
			return nil, fmt.Errorf("swarm %s: lead returned %d subtasks; max_agents is %d", s.Name, len(l.Elems), s.MaxAgents)
		}
		var tasks []subtask
		for _, e := range l.Elems {
			t := subtask{task: Str(e)}
			if d, ok := e.(*Dict); ok {
				t.task = Str(d.m["task"])
				name, _ := d.m["agent"].(string)
				var err error
				if t.member, err = member(name); err != nil {
					return nil, fmt.Errorf("swarm %s: %v", s.Name, err)
				}
			}
			tasks = append(tasks, t)
		}
		return tasks, nil
	}
	if lead == nil {
		var err error
		if lead, err = s.in.newAgent(nil, nil); err != nil {
			return nil, err
		}
		lead.Name = "planner"
		lead.Instructions = "You split work into independent subtasks for a team of agents."
	}

	var mu sync.Mutex
	var tasks []subtask
	props := map[string]any{
		"task": map[string]any{"type": "string", "description": "The subtask, with all the context it needs."},
	}
	required := []string{"task"}
	if len(names) > 1 {
		props["agent"] = map[string]any{"type": "string", "enum": names, "description": "The agent to give it to."}
		required = append(required, "agent")
	}
	assign := &Tool{
		Name:        "assign",
		Description: "Hands one subtask to an agent. Call it once per subtask.",
		Schema:      map[string]any{"type": "object", "properties": props, "required": required},
		Fn: &Builtin{Name: "assign", Fn: func(_ context.Context, _ []Value, kw *Dict) (Value, error) {
			task, _ := kwArg(kw, "task", "").(string)
			name, _ := kwArg(kw, "agent", "").(string)
			if strings.TrimSpace(task) == "" {
				return nil, fmt.Errorf("task is empty")
			}
			i, err := member(name)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			defer mu.Unlock()
			if len(tasks) >= s.MaxAgents {
				return nil, fmt.Errorf("all %d subtasks are assigned; stop assigning", s.MaxAgents)
			}
			tasks = append(tasks, subtask{i, task})
			return fmt.Sprintf("assigned subtask %d to %s", len(tasks), names[i]), nil
		}},
	}
	tools := []Value{}
	if lead.Tools != nil {
		tools = append(tools, lead.Tools)
	}
	kw := NewDict()
	kw.set("tools", NewList(append(tools, assign)...))
	planner, err := s.in.newAgent(kw, lead)
	if err != nil {
		return nil, err
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Split the task below into independent subtasks, at most %d, and hand out each one with the assign tool. ", s.MaxAgents)
	b.WriteString("Each subtask goes to a separate agent that sees only that subtask, so make it complete and self-contained. ")
	b.WriteString("Use only as many subtasks as the task needs. When done, reply with a one-line summary of the plan.\n")
	if len(names) > 1 {
		b.WriteString("\nAgents:\n")
		for i, m := range s.Members {
			fmt.Fprintf(&b, "- %s", names[i])
			if desc := memberDescription(m); desc != "" {
				fmt.Fprintf(&b, ": %s", desc)
			}
			b.WriteString("\n")
		}
	}
	fmt.Fprintf(&b, "\n<task>\n%s\n</task>", Str(input))
	if _, err := planner.Call(ctx, []Value{b.String()}, nil); err != nil {
		return nil, err
	}
	mu.Lock()
	defer mu.Unlock()
	return tasks, nil
}

func memberDescription(v Value) string {
	switch v := v.(type) {
	case *Agent:
		return v.Description
	case *Swarm:
		return v.Description
	case *Tool:
		return v.Description
	}
	return ""
}

func (s *Swarm) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return s.Name, true
	case "mode":
		return s.Mode, true
	case "agents", "members":
		return NewList(s.Members...), true
	case "lead":
		return s.Lead, true
	case "combine":
		return s.Combine, true
	case "max_agents":
		return int64(s.MaxAgents), true
	case "max_concurrency":
		return int64(s.MaxConcurrency), true
	case "run":
		return &Builtin{Name: s.Name + ".run", Fn: s.Call}, true
	}
	return nil, false
}
