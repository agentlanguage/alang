package lang

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/agentlanguage/alang/llm"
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
	with        func(kw *Dict) (Value, error) // configures a copy, as t.with(...)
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
	case "with":
		if t.with != nil {
			return &Builtin{Name: t.Name + ".with", Fn: func(_ context.Context, args []Value, kw *Dict) (Value, error) {
				if len(args) > 0 {
					return nil, fmt.Errorf("%s.with() takes keyword arguments", t.Name)
				}
				return t.with(kw)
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
func toolFromFunction(fn *Function, name, desc string) *Tool {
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
		if t, ok := annotTypes[p.Type]; ok {
			prop["type"] = t
			if t == "array" {
				prop["items"] = map[string]any{}
			}
		} else if p.Type != "" && p.Type != "any" {
			// a string annotation doubles as a description
			prop["type"] = "string"
			prop["description"] = p.Type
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
	return &Tool{Name: sanitizeToolName(name), Description: desc, Schema: schema, Fn: fn}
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
func (in *Interp) collectTools(v Value, out *[]llm.Tool, seen map[string]bool) error {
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
			if err := in.collectTools(e, out, seen); err != nil {
				return err
			}
		}
		return nil
	case interface{ toolList() []*Tool }: // toolsets and MCP servers
		for _, t := range v.toolList() {
			if err := in.collectTools(t, out, seen); err != nil {
				return err
			}
		}
		return nil
	case *Tool:
		t := v
		return add(llm.Tool{Name: t.Name, Description: t.Description, Schema: t.Schema,
			Run: func(ctx context.Context, input json.RawMessage) (string, error) {
				kw, err := decodeArgs(input)
				if err != nil {
					return "", err
				}
				res, err := t.Fn.Call(ctx, nil, kw)
				if err != nil {
					return "", err
				}
				return toolOutput(res), nil
			}})
	case *Function:
		return in.collectTools(toolFromFunction(v, "", ""), out, seen)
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

// Agent is an LLM with a system prompt and tools. Calling an agent runs it
// on a fresh conversation; agent.chat() keeps history between calls.
type Agent struct {
	in          *Interp
	Name        string
	Description string
	Model       string
	System      Value // string or callable producing a string
	Tools       Value
	MaxTurns    int
	MaxTokens   int64
	Effort      string

	mu    sync.Mutex
	state any
	turns []llm.Turn
}

func (a *Agent) String() string { return fmt.Sprintf("<agent %s>", a.Name) }

// oneFunction reports whether a call is agent(fn) or swarm(fn), as made
// by the @agent and @swarm decorators.
func oneFunction(args []Value, kw *Dict) (*Function, bool) {
	if len(args) != 1 || (kw != nil && len(kw.keys) > 0) {
		return nil, false
	}
	fn, ok := args[0].(*Function)
	return fn, ok && fn.Expr == nil
}

// declFields runs the body of an @agent or @swarm def in a fresh scope and
// returns its local bindings as constructor fields. The function's name
// and docstring become the name and description. Locals whose names
// start with _ are helpers and are not passed on.
func declFields(ctx context.Context, kind string, fn *Function) (*Dict, error) {
	if len(fn.Params) > 0 {
		return nil, fmt.Errorf("@%s def %s() takes no parameters", kind, fn.Name)
	}
	scope := NewEnv(fn.Env)
	v, err := fn.in.execBlock(ctx, scope, fn.Body)
	var ret *returnSignal
	if errors.As(err, &ret) {
		return nil, fmt.Errorf("@%s def %s(): return is not allowed; assign fields instead", kind, fn.Name)
	}
	if err != nil {
		return nil, err
	}
	names := scope.Names()
	sort.Strings(names)
	kw := NewDict()
	kw.set("name", fn.Name)
	doc := fn.Doc
	if s, ok := v.(string); ok && doc == "" && len(names) == 0 {
		doc = s // the body is only a docstring
	}
	if doc != "" {
		kw.set("description", doc)
	}
	for _, n := range names {
		if !strings.HasPrefix(n, "_") {
			val, _ := scope.Get(n)
			kw.set(n, val)
		}
	}
	return kw, nil
}

var agentFields = map[string]bool{
	"name": true, "description": true, "model": true, "system": true, "tools": true,
	"max_turns": true, "max_tokens": true, "effort": true,
}

func (in *Interp) newAgent(kw *Dict, base *Agent) (*Agent, error) {
	a := &Agent{in: in, Name: "agent", Model: in.Model, MaxTurns: 20, MaxTokens: 16000}
	if base != nil {
		a = &Agent{in: in, Name: base.Name, Description: base.Description, Model: base.Model,
			System: base.System, Tools: base.Tools, MaxTurns: base.MaxTurns, MaxTokens: base.MaxTokens, Effort: base.Effort}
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
		case "description":
			a.Description, err = asString(v, k)
		case "model":
			a.Model, err = asString(v, k)
		case "effort":
			a.Effort, err = asString(v, k)
		case "system":
			a.System = v
		case "tools":
			a.Tools = v
		case "max_turns":
			var n int64
			n, err = asInt(v, k)
			a.MaxTurns = int(n)
		case "max_tokens":
			a.MaxTokens, err = asInt(v, k)
		}
		if err != nil {
			return nil, fmt.Errorf("agent: %v", err)
		}
	}
	// validate tools early so mistakes surface at definition time
	var tools []llm.Tool
	if err := in.collectTools(a.Tools, &tools, map[string]bool{}); err != nil {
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
	system, err := a.renderSystem(ctx, prompt)
	if err != nil {
		return nil, err
	}
	var tools []llm.Tool
	if err := in.collectTools(a.Tools, &tools, map[string]bool{}); err != nil {
		return nil, fmt.Errorf("agent %s: %v", a.Name, err)
	}
	req := llm.Request{
		Model: a.Model, System: system, Prompt: prompt, Tools: tools,
		MaxTokens: a.MaxTokens, MaxTurns: a.MaxTurns, Effort: a.Effort, State: state,
	}
	if in.Trace != nil {
		name := a.Name
		req.OnEvent = func(e llm.Event) { in.Trace(Event{Agent: name, Event: e}) }
	}
	res, err := in.LLM.Run(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("agent %s: %w", a.Name, err)
	}
	return res, nil
}

// renderSystem evaluates the system prompt. A callable system prompt is
// re-rendered on every run (with the prompt if it takes an argument),
// which keeps context templates fresh.
func (a *Agent) renderSystem(ctx context.Context, prompt string) (string, error) {
	switch s := a.System.(type) {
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
			return "", fmt.Errorf("agent %s: rendering system prompt: %w", a.Name, err)
		}
		return Str(v), nil
	}
	return Str(a.System), nil
}

func (a *Agent) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return a.Name, true
	case "description":
		return a.Description, true
	case "model":
		return a.Model, true
	case "system":
		return a.System, true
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
	case "with":
		// functional update: returns a new agent with some fields replaced
		return &Builtin{Name: a.Name + ".with", Fn: func(_ context.Context, args []Value, kw *Dict) (Value, error) {
			if len(args) > 0 {
				return nil, fmt.Errorf("with() takes keyword arguments only")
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
//	supervisor  `lead` gets every member as a delegation tool
//	roundrobin  members take turns on a shared transcript for `rounds`
type Swarm struct {
	in          *Interp
	Name        string
	Description string
	Mode        string
	Members     []Value
	Lead        Value
	Combine     Value
	Rounds      int
}

func (s *Swarm) String() string { return fmt.Sprintf("<swarm %s (%s)>", s.Name, s.Mode) }

func (in *Interp) newSwarm(kw *Dict) (*Swarm, error) {
	s := &Swarm{in: in, Name: "swarm", Mode: "pipeline", Rounds: 2}
	if kw == nil {
		return nil, fmt.Errorf("swarm: expected agents=[...]")
	}
	for _, k := range kw.keys {
		v := kw.m[k]
		var err error
		switch k {
		case "name":
			s.Name, err = asString(v, k)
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
		case "rounds":
			var n int64
			n, err = asInt(v, k)
			s.Rounds = int(n)
		default:
			return nil, fmt.Errorf("swarm: unknown field %q", k)
		}
		if err != nil {
			return nil, fmt.Errorf("swarm: %v", err)
		}
	}
	for i, m := range s.Members {
		if _, ok := m.(Callable); !ok {
			return nil, fmt.Errorf("swarm %s: member %d (%s) is not callable", s.Name, i, typeName(m))
		}
	}
	switch s.Mode {
	case "pipeline", "parallel", "roundrobin":
	case "supervisor":
		if _, ok := s.Lead.(*Agent); !ok {
			return nil, fmt.Errorf("swarm %s: supervisor mode needs lead=<agent>", s.Name)
		}
	default:
		return nil, fmt.Errorf("swarm %s: unknown mode %q (pipeline, parallel, supervisor, roundrobin)", s.Name, s.Mode)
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
		results := make([]Value, len(s.Members))
		errs := make([]error, len(s.Members))
		var wg sync.WaitGroup
		pctx, cancel := context.WithCancel(ctx)
		defer cancel()
		for i, m := range s.Members {
			wg.Go(func() {
				results[i], errs[i] = m.(Callable).Call(pctx, []Value{input}, nil)
				if errs[i] != nil {
					cancel() // one failure stops the siblings
				}
			})
		}
		wg.Wait()
		d := NewDict()
		// report the root failure rather than a sibling's cancellation
		for _, err := range errs {
			if err != nil && !errors.Is(err, context.Canceled) {
				return nil, err
			}
		}
		for i, m := range s.Members {
			if errs[i] != nil {
				return nil, errs[i]
			}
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
	case "supervisor":
		lead := s.Lead.(*Agent)
		tools := []Value{}
		if lead.Tools != nil {
			tools = append(tools, lead.Tools)
		}
		tools = append(tools, s.Members...)
		kw := NewDict()
		kw.set("tools", NewList(tools...))
		boss, err := s.in.newAgent(kw, lead)
		if err != nil {
			return nil, err
		}
		return boss.Call(ctx, []Value{input}, nil)
	case "roundrobin":
		var transcript []string
		var last Value
		for r := 0; r < s.Rounds; r++ {
			for i, m := range s.Members {
				name := memberName(m, i)
				prompt := fmt.Sprintf("%s\n\n", Str(input))
				if len(transcript) > 0 {
					prompt += "Discussion so far:\n" + strings.Join(transcript, "\n\n") + "\n\n"
				}
				prompt += fmt.Sprintf("You are %s (round %d of %d). Add your contribution.", name, r+1, s.Rounds)
				out, err := call(m, prompt)
				if err != nil {
					return nil, err
				}
				last = out
				transcript = append(transcript, fmt.Sprintf("[%s]: %s", name, Str(out)))
			}
		}
		return last, nil
	}
	return nil, fmt.Errorf("swarm %s: unknown mode %q", s.Name, s.Mode)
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
	case "run":
		return &Builtin{Name: s.Name + ".run", Fn: s.Call}, true
	}
	return nil, false
}
