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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
)

// OpenAIPrefix routes a model to OpenAI: "openai/gpt-5.1" asks the server
// for "gpt-5.1".
const OpenAIPrefix = "openai/"

// OpenAI runs agents on any server that speaks the OpenAI Chat Completions
// API (OpenAI, LiteLLM, vLLM, Ollama, ...).
type OpenAI struct {
	BaseURL string // e.g. https://api.openai.com/v1
	APIKey  string // sent as a bearer token when not empty
	Client  *http.Client
}

// NewOpenAI returns a provider configured from OPENAI_BASE_URL (default
// https://api.openai.com/v1) and OPENAI_API_KEY.
func NewOpenAI() *OpenAI {
	base := os.Getenv("OPENAI_BASE_URL")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	return &OpenAI{BaseURL: base, APIKey: os.Getenv("OPENAI_API_KEY"), Client: http.DefaultClient}
}

type openaiMessage struct {
	Role       string           `json:"role"`
	Content    *string          `json:"content"` // null on assistant turns with only tool calls
	ToolCalls  []openaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type openaiState struct {
	messages   []openaiMessage
	transcript []Turn
}

// openaiEfforts maps Request.Effort to reasoning_effort.
var openaiEfforts = map[string]string{
	"minimal": "minimal", "low": "low", "medium": "medium", "high": "high",
	"xhigh": "high", "max": "high", // highest level the API accepts
}

func (o *OpenAI) Run(ctx context.Context, req Request) (*Result, error) {
	var st openaiState
	if prev, ok := req.State.(*openaiState); ok && prev != nil {
		// copy so a failed run doesn't corrupt the caller's state
		st.messages = append(st.messages, prev.messages...)
		st.transcript = append(st.transcript, prev.transcript...)
	}
	st.messages = append(st.messages, openaiMessage{Role: "user", Content: &req.Prompt})
	st.transcript = append(st.transcript, Turn{Role: "user", Text: req.Prompt})

	byName := make(map[string]Tool, len(req.Tools))
	var tools []map[string]any
	for _, t := range req.Tools {
		schema := t.Schema
		if schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": schema,
		}})
		byName[t.Name] = t
	}

	body := map[string]any{"model": strings.TrimPrefix(req.Model, OpenAIPrefix)}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	if req.MaxTokens > 0 {
		body["max_completion_tokens"] = req.MaxTokens
	}
	if e, ok := openaiEfforts[req.Effort]; ok {
		body["reasoning_effort"] = e
	}

	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 20
	}
	for turn := 0; turn < maxTurns; turn++ {
		msgs := st.messages
		if req.System != "" {
			msgs = append([]openaiMessage{{Role: "system", Content: &req.System}}, msgs...)
		}
		body["messages"] = msgs
		msg, finish, err := o.complete(ctx, body)
		if err != nil {
			return nil, err
		}
		st.messages = append(st.messages, msg)

		text := ""
		if msg.Content != nil {
			text = *msg.Content
		}
		if text != "" {
			st.transcript = append(st.transcript, Turn{Role: "assistant", Text: text})
			if req.OnEvent != nil && len(msg.ToolCalls) > 0 {
				req.OnEvent(Event{Kind: EventText, Output: text})
			}
		}

		switch finish {
		case "content_filter":
			return nil, errors.New("model declined the request (content_filter)")
		case "length":
			if len(msg.ToolCalls) > 0 || text == "" {
				return nil, fmt.Errorf("response hit max_tokens (%d); raise max_tokens on the agent", req.MaxTokens)
			}
		}
		if len(msg.ToolCalls) == 0 {
			return &Result{Text: text, State: &st, Transcript: st.transcript}, nil
		}

		// Run all tool calls concurrently; each result is its own "tool"
		// message, in call order.
		results := make([]openaiMessage, len(msg.ToolCalls))
		var wg sync.WaitGroup
		for i, call := range msg.ToolCalls {
			wg.Go(func() {
				input := call.Function.Arguments
				if strings.TrimSpace(input) == "" {
					input = "{}"
				}
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolCall, Tool: call.Function.Name, Input: input})
				}
				out, isErr := runTool(ctx, byName, call.Function.Name, json.RawMessage(input))
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolResult, Tool: call.Function.Name, Output: out, IsError: isErr})
				}
				if isErr {
					out = "error: " + out
				}
				results[i] = openaiMessage{Role: "tool", Content: &out, ToolCallID: call.ID}
			})
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st.messages = append(st.messages, results...)
	}
	return nil, fmt.Errorf("agent exceeded max_turns (%d)", maxTurns)
}

// complete makes one chat completions call and returns the first choice.
func (o *OpenAI) complete(ctx context.Context, body map[string]any) (openaiMessage, string, error) {
	var msg openaiMessage
	data, err := json.Marshal(body)
	if err != nil {
		return msg, "", err
	}
	hreq, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(o.BaseURL, "/")+"/chat/completions", bytes.NewReader(data))
	if err != nil {
		return msg, "", err
	}
	hreq.Header.Set("Content-Type", "application/json")
	if o.APIKey != "" {
		hreq.Header.Set("Authorization", "Bearer "+o.APIKey)
	}
	client := o.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return msg, "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return msg, "", err
	}
	var out struct {
		Choices []struct {
			Message      openaiMessage `json:"message"`
			FinishReason string        `json:"finish_reason"`
		} `json:"choices"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	jerr := json.Unmarshal(raw, &out)
	switch {
	case resp.StatusCode/100 != 2 || out.Error != nil:
		detail := strings.TrimSpace(string(raw))
		if out.Error != nil && out.Error.Message != "" {
			detail = out.Error.Message
		}
		return msg, "", fmt.Errorf("openai: %s: %s", resp.Status, detail)
	case jerr != nil:
		return msg, "", fmt.Errorf("openai: decoding response: %w", jerr)
	case len(out.Choices) == 0:
		return msg, "", errors.New("openai: response has no choices")
	}
	msg = out.Choices[0].Message
	msg.Role = "assistant"
	for i := range msg.ToolCalls {
		msg.ToolCalls[i].Type = "function"
	}
	return msg, out.Choices[0].FinishReason, nil
}
