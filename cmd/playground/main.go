//go:build js && wasm

// Command playground is the alang interpreter compiled to WebAssembly for
// the browser playground in ../../playground. It exposes a global object:
//
//	alang.version                      interpreter version
//	alang.run(code, opts, onEvent)     run a program; returns a Promise
//	alang.cancel()                     stop the running program
//
// opts holds {anthropicKey, geminiKey, model}. Without keys, agents talk
// to an offline demo model. onEvent receives {type, ...} objects:
//
//	{type: "out", text}                       print output
//	{type: "err", text}                       error output
//	{type: "trace", agent, run, kind, tool, input, output, isError}
//
// The Promise resolves to {value, text, error, exit}, where text is the
// result itself when it is a string.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"github.com/anthropics/anthropic-sdk-go/option"
	"google.golang.org/genai"

	"github.com/agentlanguage/alang/lang"
	"github.com/agentlanguage/alang/llm"
)

var (
	mu     sync.Mutex
	cancel context.CancelFunc
)

func main() {
	js.Global().Set("alang", js.ValueOf(map[string]any{
		"version": lang.Version,
		"run":     js.FuncOf(run),
		"cancel": js.FuncOf(func(js.Value, []js.Value) any {
			mu.Lock()
			if cancel != nil {
				cancel()
			}
			mu.Unlock()
			return nil
		}),
	}))
	select {}
}

func run(_ js.Value, args []js.Value) any {
	code := args[0].String()
	opts, onEvent := args[1], args[2]
	emit := func(m map[string]any) { onEvent.Invoke(js.ValueOf(m)) }

	ctx, stop := context.WithCancel(context.Background())
	mu.Lock()
	if cancel != nil {
		cancel()
	}
	cancel = stop
	mu.Unlock()

	return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, p []js.Value) any {
		resolve := p[0]
		go func() {
			defer stop()
			in := newInterp(opts, emit)
			defer in.Close()
			v, err := in.Eval(ctx, code)
			res := map[string]any{}
			var exit *lang.ExitError
			switch {
			case errors.As(err, &exit):
				res["exit"] = exit.Code
			case errors.Is(err, context.Canceled):
				res["error"] = "stopped"
			case err != nil:
				res["error"] = err.Error()
			case v != nil:
				res["value"] = lang.Repr(v)
				if s, ok := v.(string); ok {
					res["text"] = s
				}
			}
			resolve.Invoke(js.ValueOf(res))
		}()
		return nil
	}))
}

func newInterp(opts js.Value, emit func(map[string]any)) *lang.Interp {
	in := lang.New(provider(opts))
	if m := str(opts, "model"); m != "" {
		in.Model = m
	}
	in.Out = writer{"out", emit}
	in.Err = writer{"err", emit}
	in.Trace = func(e lang.Event) {
		emit(map[string]any{
			"type":    "trace",
			"agent":   e.Agent,
			"run":     e.Run,
			"kind":    string(e.Kind),
			"tool":    e.Tool,
			"input":   e.Input,
			"output":  e.Output,
			"isError": e.IsError,
		})
	}
	// the browser has no files, shell, terminal or subprocesses
	for _, name := range []string{"fs", "bash", "mcp", "read", "write", "load", "input"} {
		in.Builtins.Set(name, &lang.Builtin{Name: name, Fn: func(context.Context, []lang.Value, *lang.Dict) (lang.Value, error) {
			return nil, fmt.Errorf("%s is not available in the playground; install alang to use it", name)
		}})
	}
	return in
}

// provider routes to Claude and Gemini when keys are set, and to the demo
// model otherwise.
func provider(opts js.Value) llm.Provider {
	var claude, gemini llm.Provider = demo{}, demo{}
	if key := str(opts, "anthropicKey"); key != "" {
		claude = llm.NewAnthropic(
			option.WithAPIKey(key),
			option.WithHeader("anthropic-dangerous-direct-browser-access", "true"),
		)
	}
	if key := str(opts, "geminiKey"); key != "" {
		gemini = llm.NewGemini(&genai.ClientConfig{APIKey: key, Backend: genai.BackendGeminiAPI})
	}
	return llm.NewRouter(claude).Route("gemini-", gemini)
}

func str(v js.Value, key string) string {
	if f := v.Get(key); f.Type() == js.TypeString {
		return f.String()
	}
	return ""
}

type writer struct {
	kind string
	emit func(map[string]any)
}

func (w writer) Write(p []byte) (int, error) {
	w.emit(map[string]any{"type": w.kind, "text": string(p)})
	return len(p), nil
}

// demo is an offline stand-in for a model. It answers by describing what
// it received, so programs show how data flows between agents. A line of
// the form "call TOOL {json}" in the prompt makes it call that tool.
type demo struct{}

func (demo) Run(ctx context.Context, req llm.Request) (*llm.Result, error) {
	turns, _ := req.State.([]llm.Turn)
	turns = append(turns, llm.Turn{Role: "user", Text: req.Prompt})

	// pretend to think, so concurrency is visible in the trace
	select {
	case <-time.After(time.Duration(300+rand.IntN(600)) * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	var results []string
	for _, line := range strings.Split(req.Prompt, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimSpace(line), "call ")
		if !ok {
			continue
		}
		name, input, _ := strings.Cut(rest, " ")
		if input == "" {
			input = "{}"
		}
		var tool *llm.Tool
		for i := range req.Tools {
			if req.Tools[i].Name == name {
				tool = &req.Tools[i]
			}
		}
		if tool == nil {
			results = append(results, fmt.Sprintf("I have no tool named %s.", name))
			continue
		}
		emit(req, llm.Event{Kind: llm.EventToolCall, Tool: name, Input: input})
		out, err := tool.Run(ctx, json.RawMessage(input))
		emit(req, llm.Event{Kind: llm.EventToolResult, Tool: name, Output: out, IsError: err != nil})
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			out = "error: " + err.Error()
		}
		results = append(results, fmt.Sprintf("%s returned %s.", name, out))
	}

	var b strings.Builder
	fmt.Fprintf(&b, "(demo %s", req.Model)
	if req.System != "" {
		fmt.Fprintf(&b, ", told %q", clip(req.System, 60))
	}
	fmt.Fprintf(&b, ") ")
	if len(results) > 0 {
		b.WriteString(strings.Join(results, " "))
	} else {
		fmt.Fprintf(&b, "You said: %s", clip(req.Prompt, 400))
	}
	reply := b.String()
	turns = append(turns, llm.Turn{Role: "assistant", Text: reply})
	return &llm.Result{Text: reply, State: turns, Transcript: turns}, nil
}

func emit(req llm.Request, e llm.Event) {
	if req.OnEvent != nil {
		req.OnEvent(e)
	}
}

func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}
