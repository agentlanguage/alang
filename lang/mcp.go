package lang

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// MCPServer is a connection to a Model Context Protocol server. Its tools
// are exposed as alang tools: server.tool_name(arg=...) calls one directly,
// and passing the server in an agent's tools gives the agent all of them.
type MCPServer struct {
	Name    string
	session *mcp.ClientSession
	tools   []*Tool
	byName  map[string]*Tool
}

func (s *MCPServer) String() string {
	return fmt.Sprintf("<mcp %s: %d tools>", s.Name, len(s.tools))
}

func (s *MCPServer) Close() error { return s.session.Close() }

// connectMCP starts (command=...) or connects to (url=...) an MCP server.
func (in *Interp) connectMCP(ctx context.Context, kw *Dict) (*MCPServer, error) {
	if kw == nil {
		return nil, fmt.Errorf("mcp: expected command=... or url=...")
	}
	name := "mcp"
	var command, url string
	var args []string
	var env []string
	headers := map[string]string{}
	for _, k := range kw.keys {
		v := kw.m[k]
		var err error
		switch k {
		case "name":
			name, err = asString(v, k)
		case "command":
			command, err = asString(v, k)
		case "url":
			url, err = asString(v, k)
		case "args":
			l, ok := v.(*List)
			if !ok {
				return nil, fmt.Errorf("mcp: args must be a list")
			}
			for _, a := range l.Elems {
				args = append(args, Str(a))
			}
		case "env":
			d, ok := v.(*Dict)
			if !ok {
				return nil, fmt.Errorf("mcp: env must be a dict")
			}
			for _, ek := range d.keys {
				env = append(env, ek+"="+Str(d.m[ek]))
			}
		case "headers":
			d, ok := v.(*Dict)
			if !ok {
				return nil, fmt.Errorf("mcp: headers must be a dict")
			}
			for _, hk := range d.keys {
				headers[hk] = Str(d.m[hk])
			}
		case "description":
		default:
			return nil, fmt.Errorf("mcp: unknown field %q", k)
		}
		if err != nil {
			return nil, fmt.Errorf("mcp: %v", err)
		}
	}

	var transport mcp.Transport
	switch {
	case command != "" && url != "":
		return nil, fmt.Errorf("mcp %s: use either command or url, not both", name)
	case command != "":
		cmd := exec.Command(command, args...)
		cmd.Env = append(os.Environ(), env...)
		cmd.Stderr = nil // keep server logs out of the REPL
		transport = &mcp.CommandTransport{Command: cmd}
	case url != "":
		t := &mcp.StreamableClientTransport{Endpoint: url}
		if len(headers) > 0 {
			t.HTTPClient = headerClient(headers)
		}
		transport = t
	default:
		return nil, fmt.Errorf("mcp %s: expected command=... or url=...", name)
	}

	return in.connectTransport(ctx, name, transport)
}

func (in *Interp) connectTransport(ctx context.Context, name string, transport mcp.Transport) (*MCPServer, error) {
	client := mcp.NewClient(&mcp.Implementation{Name: "alang", Version: Version}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("mcp %s: connect: %w", name, err)
	}
	s := &MCPServer{Name: name, session: session, byName: map[string]*Tool{}}
	for t, err := range session.Tools(ctx, nil) {
		if err != nil {
			session.Close()
			return nil, fmt.Errorf("mcp %s: listing tools: %w", name, err)
		}
		s.addTool(t)
	}
	in.addCloser(s)
	return s, nil
}

func (s *MCPServer) addTool(t *mcp.Tool) {
	schema, _ := roundTrip(t.InputSchema).(map[string]any)
	if schema == nil {
		schema = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	toolName := t.Name
	tool := &Tool{
		Name:        sanitizeToolName(t.Name),
		Description: t.Description,
		Schema:      schema,
	}
	tool.Fn = &Builtin{Name: s.Name + "." + t.Name, Fn: func(ctx context.Context, args []Value, kw *Dict) (Value, error) {
		input := map[string]any{}
		switch {
		case len(args) == 1 && kw == nil:
			d, ok := args[0].(*Dict)
			if !ok {
				return nil, fmt.Errorf("%s: pass arguments as keywords or a single dict", toolName)
			}
			input = ToJSON(d).(map[string]any)
		case len(args) > 0:
			return nil, fmt.Errorf("%s: pass arguments as keywords or a single dict", toolName)
		case kw != nil:
			input = ToJSON(kw).(map[string]any)
		}
		res, err := s.session.CallTool(ctx, &mcp.CallToolParams{Name: toolName, Arguments: input})
		if err != nil {
			return nil, err
		}
		text := contentText(res)
		if res.IsError {
			return nil, fmt.Errorf("%s", text)
		}
		return text, nil
	}}
	s.tools = append(s.tools, tool)
	s.byName[t.Name] = tool
	s.byName[tool.Name] = tool
}

func contentText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		switch c := c.(type) {
		case *mcp.TextContent:
			parts = append(parts, c.Text)
		case *mcp.ImageContent:
			parts = append(parts, fmt.Sprintf("[image %s, %d bytes]", c.MIMEType, len(c.Data)))
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				parts = append(parts, c.Resource.Text)
			}
		default:
			b, _ := json.Marshal(c)
			parts = append(parts, string(b))
		}
	}
	if len(parts) == 0 && res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		return string(b)
	}
	return strings.Join(parts, "\n")
}

func (s *MCPServer) Attr(name string) (Value, bool) {
	switch name {
	case "name":
		return s.Name, true
	case "tools":
		out := make([]Value, len(s.tools))
		for i, t := range s.tools {
			out[i] = t
		}
		return NewList(out...), true
	case "only":
		// fs.only("read_file", "list_directory") selects a subset of tools
		return &Builtin{Name: s.Name + ".only", Fn: func(_ context.Context, args []Value, _ *Dict) (Value, error) {
			var out []Value
			for _, a := range args {
				t, ok := s.lookup(Str(a))
				if !ok {
					return nil, fmt.Errorf("mcp %s has no tool %q", s.Name, Str(a))
				}
				out = append(out, t)
			}
			return NewList(out...), nil
		}}, true
	case "close":
		return &Builtin{Name: s.Name + ".close", Fn: func(context.Context, []Value, *Dict) (Value, error) {
			return nil, s.Close()
		}}, true
	}
	if t, ok := s.lookup(name); ok {
		return t, true
	}
	return nil, false
}

func (s *MCPServer) lookup(name string) (*Tool, bool) {
	if t, ok := s.byName[name]; ok {
		return t, true
	}
	if t, ok := s.byName[strings.ReplaceAll(name, "_", "-")]; ok {
		return t, true
	}
	return nil, false
}
