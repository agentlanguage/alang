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
	"fmt"
	"strings"
)

// Toolset is a named group of tools, such as an MCP server's tools or the
// filesystem tools. Passing a toolset in an agent's tools gives the agent
// all of them; ts.only(...) selects a subset; ts.tool_name(...) calls one.
type Toolset struct {
	Name   string
	tools  []*Tool
	byName map[string]*Tool
}

func newToolset(name string) *Toolset {
	return &Toolset{Name: name, byName: map[string]*Tool{}}
}

func (ts *Toolset) String() string {
	return fmt.Sprintf("<toolset %s: %d tools>", ts.Name, len(ts.tools))
}

func (ts *Toolset) toolList() []*Tool { return ts.tools }

// add registers t, also under alias (an original, unsanitized name).
func (ts *Toolset) add(t *Tool, alias string) {
	ts.tools = append(ts.tools, t)
	ts.byName[t.Name] = t
	if alias != "" {
		ts.byName[alias] = t
	}
}

func (ts *Toolset) lookup(name string) (*Tool, bool) {
	if t, ok := ts.byName[name]; ok {
		return t, true
	}
	// tool-name is reachable as ts.tool_name
	if t, ok := ts.byName[strings.ReplaceAll(name, "_", "-")]; ok {
		return t, true
	}
	return nil, false
}

func (ts *Toolset) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return ts.Name, true
	case "tools":
		out := make([]Value, len(ts.tools))
		for i, t := range ts.tools {
			out[i] = t
		}
		return NewList(out...), true
	case "only":
		return &Builtin{Name: ts.Name + ".only", Fn: func(_ context.Context, args []Value, _ *Dict) (Value, error) {
			var out []Value
			for _, a := range args {
				t, ok := ts.lookup(Str(a))
				if !ok {
					return nil, fmt.Errorf("%s has no tool %q", ts.Name, Str(a))
				}
				out = append(out, t)
			}
			return NewList(out...), nil
		}}, true
	}
	if t, ok := ts.lookup(name); ok {
		return t, true
	}
	return nil, false
}

// nativeTool builds a tool implemented in Go. From alang it accepts
// keyword arguments or positional ones in parameter order.
func nativeTool(name, desc string, params []ToolParam, fn func(ctx context.Context, args *Dict) (Value, error)) *Tool {
	props := map[string]any{}
	var required []string
	for _, p := range params {
		prop := map[string]any{"type": p.Type}
		if p.Description != "" {
			prop["description"] = p.Description
		}
		props[p.Name] = prop
		if p.Required {
			required = append(required, p.Name)
		}
	}
	schema := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		schema["required"] = required
	}
	call := func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		if len(args) > len(params) {
			return nil, fmt.Errorf("%s() takes at most %d arguments", name, len(params))
		}
		d := NewDict()
		for i, a := range args {
			d.set(params[i].Name, a)
		}
		if kw != nil {
			for _, k := range kw.keys {
				if _, dup := d.m[k]; dup {
					return nil, fmt.Errorf("%s() got multiple values for %s", name, k)
				}
				d.set(k, kw.m[k])
			}
		}
		for _, p := range params {
			if _, ok := d.m[p.Name]; !ok && p.Required {
				return nil, fmt.Errorf("%s() missing required argument %s", name, p.Name)
			}
		}
		return fn(ctx, d)
	}
	return &Tool{Name: name, Description: desc, Schema: schema, Fn: &Builtin{Name: name, Fn: call}}
}
