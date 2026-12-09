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
	"fmt"
	"strings"
	"sync"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
	"github.com/anthropics/anthropic-sdk-go/packages/param"
	"github.com/anthropics/anthropic-sdk-go/shared/constant"
)

// Anthropic runs agents on Claude via the Messages API.
type Anthropic struct {
	opts []option.RequestOption

	once   sync.Once
	client anthropic.Client
}

// NewAnthropic returns a provider. Credentials are resolved by the SDK
// (ANTHROPIC_API_KEY, `ant auth login` profiles, ...) on first use.
func NewAnthropic(opts ...option.RequestOption) *Anthropic {
	return &Anthropic{opts: opts}
}

type anthropicState struct {
	messages   []anthropic.BetaMessageParam
	transcript []Turn
}

func (a *Anthropic) Run(ctx context.Context, req Request) (*Result, error) {
	a.once.Do(func() { a.client = anthropic.NewClient(a.opts...) })

	var st anthropicState
	if prev, ok := req.State.(*anthropicState); ok && prev != nil {
		// copy so a failed run doesn't corrupt the caller's state
		st.messages = append(st.messages, prev.messages...)
		st.transcript = append(st.transcript, prev.transcript...)
	}
	st.messages = append(st.messages, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(req.Prompt)))
	st.transcript = append(st.transcript, Turn{Role: "user", Text: req.Prompt})

	tools := make([]anthropic.BetaToolUnionParam, 0, len(req.Tools))
	byName := make(map[string]Tool, len(req.Tools))
	for _, t := range req.Tools {
		schema := anthropic.BetaToolInputSchemaParam{Properties: map[string]any{}}
		if p, ok := t.Schema["properties"]; ok {
			schema.Properties = p
		}
		if r, ok := t.Schema["required"].([]string); ok {
			schema.Required = r
		} else if r, ok := t.Schema["required"].([]any); ok {
			for _, x := range r {
				if s, ok := x.(string); ok {
					schema.Required = append(schema.Required, s)
				}
			}
		}
		tp := anthropic.BetaToolParam{Name: t.Name, InputSchema: schema}
		if t.Description != "" {
			tp.Description = param.NewOpt(t.Description)
		}
		tools = append(tools, anthropic.BetaToolUnionParam{OfTool: &tp})
		byName[t.Name] = t
	}

	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(req.Model),
		MaxTokens: req.MaxTokens,
		Tools:     tools,
		// Server-side refusal fallback: if a safety classifier declines the
		// request, the API re-serves it on a fallback model in the same call.
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamUnion{OfDefault: constant.ValueOf[constant.Default]()},
	}
	if req.System != "" {
		params.System = []anthropic.BetaTextBlockParam{{Text: req.System}}
	}
	if req.Effort != "" {
		params.OutputConfig = anthropic.BetaOutputConfigParam{Effort: anthropic.BetaOutputConfigEffort(req.Effort)}
	}

	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 20
	}
	for turn := 0; turn < maxTurns; turn++ {
		params.Messages = st.messages
		resp, err := a.client.Beta.Messages.New(ctx, params)
		if err != nil {
			return nil, err
		}
		st.messages = append(st.messages, resp.ToParam())

		var text strings.Builder
		var calls []anthropic.BetaToolUseBlock
		for _, block := range resp.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				text.WriteString(b.Text)
			case anthropic.BetaToolUseBlock:
				calls = append(calls, b)
			}
		}
		if text.Len() > 0 {
			st.transcript = append(st.transcript, Turn{Role: "assistant", Text: text.String()})
			if req.OnEvent != nil && len(calls) > 0 {
				req.OnEvent(Event{Kind: EventText, Output: text.String()})
			}
		}

		switch resp.StopReason {
		case anthropic.BetaStopReasonRefusal:
			return nil, fmt.Errorf("model declined the request (%s): %s", resp.StopDetails.Category, resp.StopDetails.Explanation)
		case anthropic.BetaStopReasonMaxTokens:
			if len(calls) > 0 || text.Len() == 0 {
				return nil, fmt.Errorf("response hit max_tokens (%d); raise max_tokens on the agent", req.MaxTokens)
			}
		}
		if resp.StopReason != anthropic.BetaStopReasonToolUse || len(calls) == 0 {
			return &Result{Text: text.String(), State: &st, Transcript: st.transcript}, nil
		}

		// Run all tool calls concurrently and return every result in a
		// single user message.
		results := make([]anthropic.BetaContentBlockParamUnion, len(calls))
		var wg sync.WaitGroup
		for i, call := range calls {
			wg.Go(func() {
				input := json.RawMessage(call.JSON.Input.Raw())
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolCall, Tool: call.Name, Input: string(input)})
				}
				out, isErr := runTool(ctx, byName, call.Name, input)
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolResult, Tool: call.Name, Output: out, IsError: isErr})
				}
				results[i] = anthropic.NewBetaToolResultBlock(call.ID, out, isErr)
			})
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st.messages = append(st.messages, anthropic.NewBetaUserMessage(results...))
	}
	return nil, fmt.Errorf("agent exceeded max_turns (%d)", maxTurns)
}

func runTool(ctx context.Context, tools map[string]Tool, name string, input json.RawMessage) (string, bool) {
	t, ok := tools[name]
	if !ok {
		return fmt.Sprintf("unknown tool %q", name), true
	}
	if !json.Valid(input) {
		return "INVALID_JSON: tool input was not valid JSON", true
	}
	out, err := t.Run(ctx, input)
	if err != nil {
		return err.Error(), true
	}
	if out == "" {
		out = "(empty result)"
	}
	return out, false
}
