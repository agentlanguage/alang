package lang

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/agentlanguage/alang/llm"
)

func eval(t *testing.T, in *Interp, src string) Value {
	t.Helper()
	v, err := in.Eval(context.Background(), src)
	if err != nil {
		t.Fatalf("eval %q: %v", src, err)
	}
	return v
}

func TestExpressions(t *testing.T) {
	tests := []struct{ src, want string }{
		{"1 + 2 * 3", "7"},
		{"2 ** 3 ** 2", "512"},
		{"-7 // 2, -7 % 3, 7 / 2", "[-4, 2, 3.5]"},
		{"1 < 2 < 3, 3 > 2 > 2", "[True, False]"},
		{`"a" + "b" * 2`, `"abb"`},
		{"[1, 2, 3][-1], [1, 2, 3][1:], 'hello'[::-1]", `[3, [2, 3], "olleh"]`},
		{"x if False else 'no' if 0 else 'yes'", `"yes"`},
		{"not 1 or 0 and 2", "0"},
		{"3 in [1, 2, 3], 'z' not in 'abc', None is None", "[True, True, True]"},
		{"{'a': 1} | {'b': 2, 'a': 3}", `{"a": 3, "b": 2}`},
		{"[*[1, 2], 3, *[4]]", "[1, 2, 3, 4]"},
		{"{**{'a': 1}, 'b': 2}", `{"a": 1, "b": 2}`},
		{"[x * x for x in range(6) if x % 2]", "[1, 9, 25]"},
		{"{k: v for k, v in [['a', 1], ['b', 2]]}", `{"a": 1, "b": 2}`},
		{"sum(x for x in range(4))", "6"},
		{"[1, 2, 3] |> map(lambda x: x + 1) |> sum", "9"},
		{"range(5) |> filter(lambda x: x > 2)", "[3, 4]"},
		{"map(lambda x: x * 2, [1, 2])", "[2, 4]"},
		{"reduce([1, 2, 3], lambda a, b: a * b)", "6"},
		{"sorted(['bb', 'a', 'ccc'], key=len, reverse=True)", `["ccc", "bb", "a"]`},
		{"zip([1, 2], 'ab') |> list", `[[1, "a"], [2, "b"]]`},
		{"enumerate(['x'], start=1)", `[[1, "x"]]`},
		{"'a,b' |> split(',') |> join('-')", `"a-b"`},
		{"' Hi '.strip().upper(), 'a b'.split()", `["HI", ["a", "b"]]`},
		{"{'a': 1}.a, {'a': 1}.get('b', 2), keys({'x': 0})", `[1, 2, ["x"]]`},
		{"json({'b': [1, 2.5, None, True], 'a': 'x'})", `'{"b":[1,2.5,null,true],"a":"x"}'`},
		{`parse_json('{"z": 1, "a": [1.5]}')`, `{"z": 1, "a": [1.5]}`},
		{"try(lambda: error('boom'), lambda e: 'caught ' + e)", `"caught boom"`},
		{"try(lambda: 1 / 0, 'fallback')", `"fallback"`},
		{"partial(lambda a, b: a - b, 10)(3)", "7"},
		{"max([3, 9, 2]), min(4, 1, 7), abs(-2), round(2.5)", "[9, 1, 2, 2]"},
		{"len('héllo'), str(1.0), int('42'), float('1.5'), bool([])", `[5, "1.0", 42, 1.5, False]`},
		{"f'{1 + 1}{{x}}'", `"2{x}"`},
		{`f"{'q'!r}"`, `'"q"'`},
	}
	for _, tt := range tests {
		in := New(nil)
		v, err := in.Eval(context.Background(), tt.src)
		if err != nil {
			t.Errorf("%s: %v", tt.src, err)
			continue
		}
		if got := Repr(v); got != tt.want {
			t.Errorf("%s = %s, want %s", tt.src, got, tt.want)
		}
	}
}

func TestStatements(t *testing.T) {
	in := New(nil)
	var out bytes.Buffer
	in.Out = &out
	eval(t, in, `
def fact(n):
    """Factorial."""
    1 if n <= 1 else n * fact(n - 1)

def classify(n):
    if n < 0:
        return "neg"
    elif n == 0:
        return "zero"
    "pos"

def swap(p):
    a, b = p
    return b, a

def total(*xs, scale=1):
    sum(xs) * scale

compose = lambda f, g: lambda x: g(f(x))
inc = lambda x: x + 1
for i in range(3):
    print(i, classify(i - 1), end=";")
print()
print(fact(10), swap([1, 2]), total(1, 2, 3, scale=2), compose(inc, inc)(0))
print(fact.doc)
`)
	want := "0 neg;1 zero;2 pos;\n3628800 [2, 1] 12 2\nFactorial.\n"
	if out.String() != want {
		t.Errorf("got %q, want %q", out.String(), want)
	}
}

func TestErrors(t *testing.T) {
	tests := []struct{ src, want string }{
		{"x.y = 1", "immutable"},
		{"undefined", `name "undefined" is not defined`},
		{"1 + 'a'", "line 1:"},
		{"return 1", "outside function"},
		{"def f(a): a\nf()", "missing"},
		{"[1][5]", "out of range"},
		{"def f():\nreturn 1", "indented block"},
		{"assert(1 == 2, 'math')", "assertion failed: math"},
		{"agent a:\n    system = 'x'", "write `@agent` above `def a():`"},
		{"@agent\ndef a():\n    sytem = 'x'", `unknown field "sytem"`},
		{"@agent\ndef a(x):\n    system = x", "takes no parameters"},
		{"@agent\ndef a():\n    return 1", "return is not allowed"},
	}
	for _, tt := range tests {
		_, err := New(nil).Eval(context.Background(), tt.src)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%q: got error %v, want it to contain %q", tt.src, err, tt.want)
		}
	}
}

func TestTemplates(t *testing.T) {
	in := New(nil)
	v := eval(t, in, `
docs = [{"title": "A", "tags": ["x"]}, {"title": "B", "tags": []}]
user = "ada"
f"""
    Hello {user}!
    {for i, d in enumerate(docs)}
    {i + 1}. {d.title}{if d.tags} [{join(d.tags, ", ")}]{end}
    {end}
    {if len(docs) > 5}
    many
    {elif docs}
    some
    {else}
    none
    {end}
    """
`)
	want := "Hello ada!\n1. A [x]\n2. B\nsome\n"
	if v != want {
		t.Errorf("got %q, want %q", v, want)
	}
}

func TestToolSchema(t *testing.T) {
	in := New(nil)
	eval(t, in, `
@tool
def search(query: str, limit: int | None = 5, tags: list[str] = []) -> str | None:
    """Search the docs.

    Args:
        query: what to look for
        limit: max results
    """
    f"{query}:{limit}"
`)
	v, _ := in.Globals.Get("search")
	tool := v.(*Tool)
	if tool.Description != "Search the docs." {
		t.Errorf("description = %q", tool.Description)
	}
	got, _ := json.Marshal(tool.Schema)
	want := `{"properties":{"limit":{"description":"max results","type":"integer"},"query":{"description":"what to look for","type":"string"},"tags":{"items":{},"type":"array"}},"required":["query"],"type":"object"}`
	if string(got) != want {
		t.Errorf("schema:\n got %s\nwant %s", got, want)
	}
	if r := eval(t, in, `search("go", limit=2)`); r != "go:2" {
		t.Errorf("direct call = %v", r)
	}
}

func TestDecoratedAgents(t *testing.T) {
	in := New(nil)
	got := eval(t, in, `
@agent
def writer():
    """Writes haiku."""
    _style = "terse"
    system = f"You write {_style} haiku."
    effort = "low" if True else "high"

@agent
def critic():
    "Critiques haiku."

@swarm
def studio():
    agents = [writer, critic]
    mode = "roundrobin"

[writer.name, writer.description, writer.system, writer.effort,
 critic.description, studio.name, studio.mode, [a.name for a in studio.agents]]
`)
	want := `["writer", "Writes haiku.", "You write terse haiku.", "low", "Critiques haiku.", "studio", "roundrobin", ["writer", "critic"]]`
	if Repr(got) != want {
		t.Errorf("got  %s\nwant %s", Repr(got), want)
	}
}

// fakeLLM is a scripted provider. A prompt of the form
// "call TOOL {json}" makes it call that tool and report the result;
// anything else is echoed back with the system prompt.
func fakeLLM(log *[]llm.Request, mu *sync.Mutex) llm.Provider {
	return llm.ProviderFunc(func(ctx context.Context, req llm.Request) (*llm.Result, error) {
		mu.Lock()
		*log = append(*log, req)
		mu.Unlock()
		turns, _ := req.State.([]llm.Turn)
		turns = append(turns, llm.Turn{Role: "user", Text: req.Prompt})
		var reply string
		if rest, ok := strings.CutPrefix(req.Prompt, "call "); ok {
			name, input, _ := strings.Cut(rest, " ")
			var tool *llm.Tool
			for i := range req.Tools {
				if req.Tools[i].Name == name {
					tool = &req.Tools[i]
				}
			}
			if tool == nil {
				return nil, fmt.Errorf("no tool %s", name)
			}
			if req.OnEvent != nil {
				req.OnEvent(llm.Event{Kind: llm.EventToolCall, Tool: name, Input: input})
			}
			out, err := tool.Run(ctx, json.RawMessage(input))
			if err != nil {
				out = "error: " + err.Error()
			}
			reply = "tool said: " + out
		} else {
			reply = fmt.Sprintf("[%s] %s (turn %d)", req.System, req.Prompt, len(turns))
		}
		turns = append(turns, llm.Turn{Role: "assistant", Text: reply})
		return &llm.Result{Text: reply, State: turns, Transcript: turns}, nil
	})
}

func TestAgents(t *testing.T) {
	var log []llm.Request
	var mu sync.Mutex
	in := New(fakeLLM(&log, &mu))
	var events []Event
	in.Trace = func(e Event) { events = append(events, e) }

	eval(t, in, `
@tool
def add(a: int, b: int) -> int:
    "Adds two numbers."
    a + b

def persona(prompt):
    f"You are terse. Task length: {len(prompt)}"

@agent
def calc():
    """Does arithmetic."""
    system = "calc"
    tools = [add]
    model = "claude-sonnet-5"

@agent
def writer():
    system = persona
`)
	if v := eval(t, in, `calc('call add {"a": 2, "b": 3}')`); v != "tool said: 5" {
		t.Errorf("tool call: %v", v)
	}
	if len(events) != 1 || events[0].Agent != "calc" || events[0].Tool != "add" {
		t.Errorf("events = %+v", events)
	}
	if log[0].Model != "claude-sonnet-5" || log[0].Tools[0].Description != "Adds two numbers." {
		t.Errorf("request = %+v", log[0])
	}
	if v := eval(t, in, `writer("hi")`); v != "[You are terse. Task length: 2] hi (turn 1)" {
		t.Errorf("callable system: %v", v)
	}
	if v := eval(t, in, `writer("draft", topic="cats")`); v != "[You are terse. Task length: 28] draft\n\n<topic>\ncats\n</topic> (turn 1)" {
		t.Errorf("kwargs prompt: %q", v)
	}

	// chat keeps history; plain calls don't
	eval(t, in, `writer.chat("one")`)
	if v := eval(t, in, `writer.chat("two")`); !strings.HasSuffix(Str(v), "(turn 3)") {
		t.Errorf("chat: %v", v)
	}
	if v := eval(t, in, `len(writer.history)`); v != int64(4) {
		t.Errorf("history len = %v", v)
	}
	eval(t, in, `writer.reset()`)
	if v := eval(t, in, `writer.chat("again")`); !strings.HasSuffix(Str(v), "(turn 1)") {
		t.Errorf("after reset: %v", v)
	}

	// functional update
	if v := eval(t, in, `writer.with(system="other")("x")`); v != "[other] x (turn 1)" {
		t.Errorf("with: %v", v)
	}
	if v := eval(t, in, `calc.system`); v != "calc" {
		t.Errorf("with mutated original: %v", v)
	}
	if v := eval(t, in, `calc.description`); v != "Does arithmetic." {
		t.Errorf("description: %v", v)
	}

	if _, err := in.Eval(context.Background(), `agent bad:
    tools = [print]`); err == nil {
		t.Error("expected an error for a builtin tool")
	}
}

func TestSwarms(t *testing.T) {
	var log []llm.Request
	var mu sync.Mutex
	in := New(fakeLLM(&log, &mu))
	eval(t, in, `
@agent
def a():
    system = "A"
@agent
def b():
    system = "B"
@agent
def boss():
    system = "boss"
@swarm
def chain():
    agents = [a, b]
    mode = "pipeline"
both = parallel(a, b)
merged = parallel(a, b, combine=lambda r: join(values(r), " | "))
team = supervisor(boss, a, b)
debate = swarm(agents=[a, b], mode="roundrobin", rounds=1)
`)
	if v := eval(t, in, `chain("x")`); v != "[B] [A] x (turn 1) (turn 1)" {
		t.Errorf("pipeline: %v", v)
	}
	if v := Repr(eval(t, in, `both("x")`)); v != `{"a": "[A] x (turn 1)", "b": "[B] x (turn 1)"}` {
		t.Errorf("parallel: %v", v)
	}
	if v := eval(t, in, `merged("y")`); v != "[A] y (turn 1) | [B] y (turn 1)" {
		t.Errorf("combine: %v", v)
	}

	// the supervisor delegates to workers through tools
	if v := eval(t, in, `team('call a {"task": "research"}')`); v != "tool said: [A] research (turn 1)" {
		t.Errorf("supervisor: %v", v)
	}
	log = nil
	eval(t, in, `debate("topic")`)
	if len(log) != 2 || !strings.Contains(log[1].Prompt, "Discussion so far") {
		t.Errorf("roundrobin requests: %+v", log)
	}
}

func TestMCP(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	type greetArgs struct {
		Name string `json:"name" jsonschema:"who to greet"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "greet-user", Description: "Greets someone."},
		func(ctx context.Context, req *mcp.CallToolRequest, args greetArgs) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "hello " + args.Name}}}, nil, nil
		})
	ct, st := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := server.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()

	var log []llm.Request
	var mu sync.Mutex
	in := New(fakeLLM(&log, &mu))
	defer in.Close()
	srv, err := in.connectTransport(ctx, "svc", ct)
	if err != nil {
		t.Fatal(err)
	}
	in.Globals.Set("svc", srv)

	if v := eval(t, in, `svc.greet_user(name="ada")`); v != "hello ada" {
		t.Errorf("direct call: %v", v)
	}
	if v := eval(t, in, `svc.only("greet-user") |> len`); v != int64(1) {
		t.Errorf("only: %v", v)
	}
	eval(t, in, `
@agent
def greeter():
    tools = [svc]
`)
	if v := eval(t, in, `greeter('call greet-user {"name": "bob"}')`); v != "tool said: hello bob" {
		t.Errorf("agent via mcp: %v", v)
	}
	schema, _ := json.Marshal(log[0].Tools[0].Schema)
	if !strings.Contains(string(schema), "who to greet") {
		t.Errorf("schema = %s", schema)
	}
}

func TestExamplesParse(t *testing.T) {
	files, _ := filepath.Glob("../examples/*.al")
	if len(files) == 0 {
		t.Fatal("no examples found")
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Parse(string(src)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestExit(t *testing.T) {
	in := New(nil)
	for src, code := range map[string]int{
		`exit()`:                     0,
		`exit(3)`:                    3,
		`exit(code=2)`:               2,
		`try(lambda: exit(4), "no")`: 4,
		"def f():\n    exit(5)\nf()": 5,
	} {
		_, err := in.Eval(context.Background(), src)
		var exit *ExitError
		if !errors.As(err, &exit) || exit.Code != code {
			t.Errorf("%q: err = %v, want exit(%d)", src, err, code)
		}
	}
	if _, err := in.Eval(context.Background(), `exit("x")`); err == nil || !strings.Contains(err.Error(), "integer") {
		t.Errorf("bad status: %v", err)
	}
}
