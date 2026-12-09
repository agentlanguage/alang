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

package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/option"
)

func TestAnthropicToolLoop(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var betas []string
	responses := []string{
		`{"id":"m1","type":"message","role":"assistant","model":"claude-opus-5","stop_reason":"tool_use",
		  "content":[{"type":"text","text":"Let me add."},
		             {"type":"tool_use","id":"t1","name":"add","input":{"a":2,"b":3}},
		             {"type":"tool_use","id":"t2","name":"add","input":{"a":1,"b":1}}],
		  "usage":{"input_tokens":1,"output_tokens":1}}`,
		`{"id":"m2","type":"message","role":"assistant","model":"claude-opus-5","stop_reason":"end_turn",
		  "content":[{"type":"text","text":"5 and 2"}],"usage":{"input_tokens":1,"output_tokens":1}}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(b, &body)
		mu.Lock()
		bodies = append(bodies, body)
		betas = append(betas, r.Header.Get("anthropic-beta"))
		n := len(bodies)
		mu.Unlock()
		if n > len(responses) {
			http.Error(w, `{"type":"error","error":{"type":"api_error","message":"done"}}`, 500)
			return
		}
		resp := responses[n-1]
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, resp)
	}))
	defer srv.Close()

	p := NewAnthropic(option.WithBaseURL(srv.URL), option.WithAPIKey("test"), option.WithMaxRetries(0))
	var events []Event
	var evMu sync.Mutex
	res, err := p.Run(context.Background(), Request{
		Model: DefaultModel, System: "be brief", Prompt: "add things", MaxTokens: 1000,
		Tools: []Tool{{
			Name: "add", Description: "adds",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"a": map[string]any{"type": "integer"}, "b": map[string]any{"type": "integer"},
			}, "required": []any{"a", "b"}},
			Run: func(ctx context.Context, in json.RawMessage) (string, error) {
				var x struct{ A, B int }
				json.Unmarshal(in, &x)
				return strings.Repeat("|", x.A+x.B), nil
			},
		}},
		OnEvent: func(e Event) { evMu.Lock(); events = append(events, e); evMu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "5 and 2" {
		t.Errorf("text = %q", res.Text)
	}
	if len(bodies) != 2 {
		t.Fatalf("requests = %d", len(bodies))
	}
	for _, b := range betas {
		if !strings.Contains(b, "server-side-fallback") {
			t.Errorf("missing fallback beta header: %q", b)
		}
	}
	if bodies[0]["fallbacks"] != "default" {
		t.Errorf("fallbacks = %v", bodies[0]["fallbacks"])
	}
	// second request: user, assistant (with tool_use), user (both tool results in one message)
	msgs := bodies[1]["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %d", len(msgs))
	}
	results := msgs[2].(map[string]any)["content"].([]any)
	if len(results) != 2 {
		t.Fatalf("tool results = %d", len(results))
	}
	first := results[0].(map[string]any)
	if first["tool_use_id"] != "t1" || !strings.Contains(toJSON(first["content"]), "|||||") {
		t.Errorf("first result = %v", first)
	}
	if len(events) != 5 { // text + 2 calls + 2 results
		t.Errorf("events = %d", len(events))
	}

	// continuing the conversation sends the full history
	res2, err := p.Run(context.Background(), Request{Model: DefaultModel, Prompt: "again", MaxTokens: 1000, State: res.State})
	if err == nil {
		t.Errorf("expected error after scripted responses ran out, got %q", res2.Text)
	}
	if msgs := bodies[2]["messages"].([]any); len(msgs) != 5 {
		t.Errorf("continued messages = %d", len(msgs))
	}
}

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestRouter(t *testing.T) {
	named := func(name string) Provider {
		return ProviderFunc(func(ctx context.Context, req Request) (*Result, error) {
			return &Result{Text: name}, nil
		})
	}
	r := NewRouter(named("claude")).Route("gemini-", named("gemini")).Route("gemini-4-neon", named("neon"))
	for model, want := range map[string]string{
		"claude-opus-5": "claude", "gemini-4-hydrogen": "gemini", "gemini-4-neon": "neon", "": "claude",
	} {
		res, _ := r.Run(context.Background(), Request{Model: model})
		if res.Text != want {
			t.Errorf("%q routed to %s, want %s", model, res.Text, want)
		}
	}

	r.Only(Models...)
	for _, model := range append([]string{""}, Models...) {
		if _, err := r.Run(context.Background(), Request{Model: model}); err != nil {
			t.Errorf("%q: %v", model, err)
		}
	}
	for _, model := range []string{"claude-sonnet-5", "gemini-pro-latest", "claude-opus-5-x"} {
		if _, err := r.Run(context.Background(), Request{Model: model}); err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("%q: got %v, want a not allowed error", model, err)
		}
	}
}
