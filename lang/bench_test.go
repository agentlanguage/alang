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

// Benchmarks for the interpreter. Run them with
//
//	go test ./lang -run '^$' -bench . -benchmem
//
// Agent benchmarks use an in-process model that answers at once, so they
// measure the interpreter's own overhead, not model latency.

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agentlanguage/alang/internal/llm"
)

// exampleSources returns the source of every example program.
func exampleSources(b *testing.B) []string {
	b.Helper()
	paths, err := filepath.Glob("../examples/*/*.al")
	if err != nil || len(paths) == 0 {
		b.Fatalf("no examples found: %v", err)
	}
	var srcs []string
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			b.Fatal(err)
		}
		srcs = append(srcs, string(data))
	}
	return srcs
}

func exampleBytes(srcs []string) int64 {
	var n int64
	for _, s := range srcs {
		n += int64(len(s))
	}
	return n
}

func BenchmarkLex(b *testing.B) {
	srcs := exampleSources(b)
	b.SetBytes(exampleBytes(srcs))
	for b.Loop() {
		for _, s := range srcs {
			if _, err := Lex(s); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkParse(b *testing.B) {
	srcs := exampleSources(b)
	b.SetBytes(exampleBytes(srcs))
	for b.Loop() {
		for _, s := range srcs {
			if _, err := Parse(s); err != nil {
				b.Fatal(err)
			}
		}
	}
}

// BenchmarkNew measures starting an interpreter, including installing the
// builtins.
func BenchmarkNew(b *testing.B) {
	for b.Loop() {
		New(nil)
	}
}

// benchExec runs body repeatedly in an interpreter prepared with setup.
// body is parsed once, so only evaluation is measured.
func benchExec(b *testing.B, in *Interp, setup, body string) {
	b.Helper()
	ctx := context.Background()
	if in == nil {
		in = New(nil)
	}
	in.Out = io.Discard
	in.Err = io.Discard
	b.Cleanup(func() { in.Close() })
	if setup != "" {
		if _, err := in.Eval(ctx, setup); err != nil {
			b.Fatalf("setup: %v", err)
		}
	}
	prog, err := Parse(body)
	if err != nil {
		b.Fatalf("parse: %v", err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := in.execBlock(ctx, in.Globals, prog); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkArithmetic(b *testing.B) {
	benchExec(b, nil, "x = 7", "(x * 3 + 1) // 2 - x % 4 + 2 ** 5")
}

func BenchmarkFib(b *testing.B) {
	benchExec(b, nil, `
def fib(n):
    if n < 2:
        return n
    return fib(n - 1) + fib(n - 2)
`, "fib(20)")
}

func BenchmarkForLoop(b *testing.B) {
	benchExec(b, nil, `
def total(n):
    t = 0
    for i in range(n):
        t = t + i
    return t
`, "total(10000)")
}

func BenchmarkComprehension(b *testing.B) {
	benchExec(b, nil, "", "[x * x for x in range(10000) if x % 3 == 0]")
}

func BenchmarkPipes(b *testing.B) {
	benchExec(b, nil, "",
		"range(10000) |> filter(lambda n: n % 2 == 0) |> map(lambda n: n * n) |> sum")
}

// BenchmarkListAppend builds a list one element at a time. Values are
// immutable, so each step copies the list.
func BenchmarkListAppend(b *testing.B) {
	benchExec(b, nil, `
def build(n):
    xs = []
    for i in range(n):
        xs = xs + [i]
    return xs
`, "build(1000)")
}

// BenchmarkDictMerge builds a dict one key at a time with |.
func BenchmarkDictMerge(b *testing.B) {
	benchExec(b, nil, `
def build(n):
    d = {}
    for i in range(n):
        d = d | {str(i): i}
    return d
`, "build(1000)")
}

func BenchmarkDictComprehension(b *testing.B) {
	benchExec(b, nil, "", "{str(i): i for i in range(1000)}")
}

func BenchmarkAttribute(b *testing.B) {
	benchExec(b, nil, `cfg = {"model": "m", "retries": 3, "nested": {"depth": 2}}`,
		"[cfg.retries + cfg.nested.depth for _ in range(1000)]")
}

func BenchmarkStringMethods(b *testing.B) {
	benchExec(b, nil, `text = "the quick brown fox jumps over the lazy dog " * 50`,
		`text.upper().split() |> map(lambda w: w.strip()) |> join(" ")`)
}

func BenchmarkTemplate(b *testing.B) {
	benchExec(b, nil, `
orders = [{"id": i, "item": f"item {i}", "shipped": i % 2 == 0} for i in range(50)]
`, `f"""
    Recent orders:
    {for o in orders}
    - #{o.id}: {o.item} ({"shipped" if o.shipped else "pending"})
    {end}
    {if len(orders) > 10}
    That's a lot of orders.
    {end}
    """`)
}

func BenchmarkJSON(b *testing.B) {
	benchExec(b, nil, `
data = {"items": [{"id": i, "name": f"n{i}", "tags": ["a", "b"], "ok": True} for i in range(100)]}
`, "parse_json(json(data))")
}

func BenchmarkTryExcept(b *testing.B) {
	benchExec(b, nil, `
def safe(i):
    try:
        if i % 2:
            error("odd", i)
        return i
    except e:
        return 0
`, "[safe(i) for i in range(1000)]")
}

func BenchmarkRecursion(b *testing.B) {
	benchExec(b, nil, `
def countdown(n):
    if n == 0:
        return 0
    return countdown(n - 1)
`, "countdown(1000)")
}

// echoLLM answers every request at once. If the prompt names tools with
// "call NAME INPUT" lines, it calls them first, like a model would.
func echoLLM() llm.Provider {
	return llm.ProviderFunc(func(ctx context.Context, req llm.Request) (*llm.Result, error) {
		for line := range strings.Lines(req.Prompt) {
			rest, ok := strings.CutPrefix(strings.TrimSpace(line), "call ")
			if !ok {
				continue
			}
			name, input, _ := strings.Cut(rest, " ")
			for i := range req.Tools {
				if req.Tools[i].Name == name {
					if _, err := req.Tools[i].Run(ctx, json.RawMessage(input)); err != nil {
						return nil, err
					}
				}
			}
		}
		turns, _ := req.State.([]llm.Turn)
		turns = append(turns, llm.Turn{Role: "user", Text: req.Prompt}, llm.Turn{Role: "assistant", Text: "ok"})
		return &llm.Result{Text: "ok", State: turns, Transcript: turns}, nil
	})
}

func BenchmarkAgentCall(b *testing.B) {
	benchExec(b, New(echoLLM()), `a = agent(instructions="You help.")`,
		`a("hello", context="some data")`)
}

func BenchmarkAgentToolCall(b *testing.B) {
	benchExec(b, New(echoLLM()), `
@tool
def add(a: int, b: int) -> int:
    "Adds two numbers."
    return a + b

calc = agent(tools=[add])
`, `calc("call add {\"a\": 2, \"b\": 3}")`)
}

// BenchmarkAgentChat runs a two-turn chat and resets it, so the
// transcript doesn't grow across iterations.
func BenchmarkAgentChat(b *testing.B) {
	benchExec(b, New(echoLLM()), `tutor = agent(instructions="You teach.")`,
		"tutor.chat(\"first\")\ntutor.chat(\"second\")\ntutor.reset()")
}

func BenchmarkDelegation(b *testing.B) {
	benchExec(b, New(echoLLM()), `
helper = agent(description="Helps.")
lead = agent(tools=[helper])
`, `lead("call helper {\"task\": \"do it\"}")`)
}

func BenchmarkSwarmPipeline(b *testing.B) {
	benchExec(b, New(echoLLM()), `
s = swarm(agents=[agent(), agent(), agent()], mode="pipeline")
`, `s("go")`)
}

func BenchmarkSwarmParallel(b *testing.B) {
	benchExec(b, New(echoLLM()), `
s = swarm(agents=[agent(name=f"a{i}") for i in range(8)], mode="parallel")
`, `s("go")`)
}

func BenchmarkSpawnAwait(b *testing.B) {
	benchExec(b, nil, "def f(x):\n    return x * 2",
		"await [spawn f(i) for i in range(100)]")
}

func BenchmarkAsCompleted(b *testing.B) {
	benchExec(b, nil, "def f(x):\n    return x * 2",
		"[r for r in as_completed([spawn f(i) for i in range(100)])]")
}

func BenchmarkPmap(b *testing.B) {
	benchExec(b, New(echoLLM()), `a = agent()`,
		`range(100) |> pmap(lambda i: a(str(i)), limit=8)`)
}
