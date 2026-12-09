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

	"google.golang.org/genai"
)

func TestGeminiToolLoop(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var paths []string
	responses := []string{
		`{"candidates":[{"content":{"role":"model","parts":[
		    {"text":"thinking...","thought":true},
		    {"text":"Let me add."},
		    {"functionCall":{"id":"c1","name":"add","args":{"a":2,"b":3}},"thoughtSignature":"c2lnMQ=="},
		    {"functionCall":{"id":"c2","name":"add","args":{"a":1,"b":1}}}]},
		  "finishReason":"STOP"}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"5 and 2"}]},"finishReason":"STOP"}]}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var body map[string]any
		json.Unmarshal(b, &body)
		mu.Lock()
		bodies = append(bodies, body)
		paths = append(paths, r.URL.Path)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if n > len(responses) {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":400,"message":"done","status":"INVALID_ARGUMENT"}}`)
			return
		}
		io.WriteString(w, responses[n-1])
	}))
	defer srv.Close()

	p := NewGemini(&genai.ClientConfig{
		APIKey:      "test",
		Backend:     genai.BackendGeminiAPI,
		HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL},
	})
	var events []Event
	var evMu sync.Mutex
	res, err := p.Run(context.Background(), Request{
		Model: DefaultGeminiModel, System: "be brief", Prompt: "add things", MaxTokens: 1000, Effort: "high",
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
	if !strings.HasSuffix(paths[0], "/models/"+DefaultGeminiModel+":generateContent") {
		t.Errorf("path = %q", paths[0])
	}

	// first request: system instruction, tools, generation config
	first := bodies[0]
	if s := toJSON(first["systemInstruction"]); !strings.Contains(s, "be brief") {
		t.Errorf("systemInstruction = %s", s)
	}
	tools := toJSON(first["tools"])
	if !strings.Contains(tools, `"name":"add"`) || !strings.Contains(tools, `"parametersJsonSchema"`) {
		t.Errorf("tools = %s", tools)
	}
	gc := toJSON(first["generationConfig"])
	if !strings.Contains(gc, `"maxOutputTokens":1000`) || !strings.Contains(gc, `"thinkingLevel":"HIGH"`) {
		t.Errorf("generationConfig = %s", gc)
	}

	// second request: user, model (verbatim), user (both responses in one content)
	contents := bodies[1]["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("contents = %d", len(contents))
	}
	model := toJSON(contents[1])
	if !strings.Contains(model, `"thoughtSignature":"c2lnMQ=="`) || !strings.Contains(model, `"thought":true`) {
		t.Errorf("model turn not preserved: %s", model)
	}
	user := contents[2].(map[string]any)
	if user["role"] != "user" {
		t.Errorf("role = %v", user["role"])
	}
	parts := user["parts"].([]any)
	if len(parts) != 2 {
		t.Fatalf("function responses = %d", len(parts))
	}
	fr := parts[0].(map[string]any)["functionResponse"].(map[string]any)
	if fr["id"] != "c1" || fr["name"] != "add" || !strings.Contains(toJSON(fr["response"]), `"output":"|||||"`) {
		t.Errorf("first response = %v", fr)
	}
	fr2 := parts[1].(map[string]any)["functionResponse"].(map[string]any)
	if fr2["id"] != "c2" || !strings.Contains(toJSON(fr2["response"]), `"output":"||"`) {
		t.Errorf("second response = %v", fr2)
	}
	if len(events) != 5 { // text + 2 calls + 2 results
		t.Errorf("events = %d", len(events))
	}
	if events[0].Kind != EventText || events[0].Output != "Let me add." {
		t.Errorf("first event = %+v", events[0])
	}
	if len(res.Transcript) != 3 {
		t.Errorf("transcript = %d", len(res.Transcript))
	}

	// continuing the conversation sends the full history
	res2, err := p.Run(context.Background(), Request{Model: DefaultGeminiModel, Prompt: "again", MaxTokens: 1000, State: res.State})
	if err == nil {
		t.Errorf("expected error after scripted responses ran out, got %q", res2.Text)
	}
	if contents := bodies[2]["contents"].([]any); len(contents) != 5 {
		t.Errorf("continued contents = %d", len(contents))
	}
}

func TestGeminiStopReasons(t *testing.T) {
	cases := []struct {
		resp, want string
	}{
		{`{"candidates":[{"content":{"role":"model","parts":[{"text":"partial"}]},"finishReason":"MAX_TOKENS"}]}`, ""},
		{`{"candidates":[{"finishReason":"MAX_TOKENS"}]}`, "raise max_tokens"},
		{`{"candidates":[{"finishReason":"SAFETY"}]}`, "declined"},
		{`{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`, "blocked (PROHIBITED_CONTENT)"},
	}
	for _, c := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, c.resp)
		}))
		p := NewGemini(&genai.ClientConfig{APIKey: "test", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL}})
		_, err := p.Run(context.Background(), Request{Model: DefaultGeminiModel, Prompt: "hi", MaxTokens: 10})
		srv.Close()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: unexpected error %v", c.resp, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: err = %v, want %q", c.resp, err, c.want)
		}
	}
}

func TestGeminiMaxTurns(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"nope"}}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()
	p := NewGemini(&genai.ClientConfig{APIKey: "test", Backend: genai.BackendGeminiAPI, HTTPOptions: genai.HTTPOptions{BaseURL: srv.URL}})
	var outs []Event
	_, err := p.Run(context.Background(), Request{Model: DefaultGeminiModel, Prompt: "hi", MaxTokens: 10, MaxTurns: 2,
		OnEvent: func(e Event) { outs = append(outs, e) }})
	if err == nil || !strings.Contains(err.Error(), "max_turns (2)") {
		t.Errorf("err = %v", err)
	}
	if len(outs) != 4 || outs[0].Input != "{}" || !outs[1].IsError || !strings.Contains(outs[1].Output, "unknown tool") {
		t.Errorf("events = %+v", outs)
	}
}
