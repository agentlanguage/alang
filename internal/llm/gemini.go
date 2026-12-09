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
	"errors"
	"fmt"
	"strings"
	"sync"

	"google.golang.org/genai"
)

// DefaultGeminiModel is a reasonable default Gemini model id; callers
// normally pass Request.Model explicitly.
const DefaultGeminiModel = "gemini-4-hydrogen"

// Gemini runs agents on Google Gemini via the Gen AI SDK.
type Gemini struct {
	cfg *genai.ClientConfig

	once      sync.Once
	client    *genai.Client
	clientErr error
}

// NewGemini returns a provider. A nil cfg uses the SDK defaults, which read
// credentials from the environment (GEMINI_API_KEY / GOOGLE_API_KEY, or the
// Vertex AI variables). The client is created on first use.
func NewGemini(cfg *genai.ClientConfig) *Gemini {
	return &Gemini{cfg: cfg}
}

type geminiState struct {
	contents   []*genai.Content
	transcript []Turn
}

// geminiThinkingLevels maps Request.Effort to a Gemini thinking level.
var geminiThinkingLevels = map[string]genai.ThinkingLevel{
	"minimal": genai.ThinkingLevelMinimal,
	"low":     genai.ThinkingLevelLow,
	"medium":  genai.ThinkingLevelMedium,
	"high":    genai.ThinkingLevelHigh,
	"xhigh":   genai.ThinkingLevelXhigh,
	"max":     genai.ThinkingLevelXhigh, // highest level Gemini offers
}

func (g *Gemini) Run(ctx context.Context, req Request) (*Result, error) {
	g.once.Do(func() {
		var cfg *genai.ClientConfig
		if g.cfg != nil {
			c := *g.cfg // NewClient fills in defaults; don't mutate the caller's config
			cfg = &c
		}
		g.client, g.clientErr = genai.NewClient(context.Background(), cfg)
	})
	if g.clientErr != nil {
		return nil, fmt.Errorf("gemini: creating client: %w", g.clientErr)
	}

	var st geminiState
	if prev, ok := req.State.(*geminiState); ok && prev != nil {
		// copy so a failed run doesn't corrupt the caller's state
		st.contents = append(st.contents, prev.contents...)
		st.transcript = append(st.transcript, prev.transcript...)
	}
	st.contents = append(st.contents, genai.NewContentFromText(req.Prompt, genai.RoleUser))
	st.transcript = append(st.transcript, Turn{Role: "user", Text: req.Prompt})

	byName := make(map[string]Tool, len(req.Tools))
	decls := make([]*genai.FunctionDeclaration, 0, len(req.Tools))
	for _, t := range req.Tools {
		var schema any = t.Schema
		if t.Schema == nil {
			schema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		decls = append(decls, &genai.FunctionDeclaration{
			Name:                 t.Name,
			Description:          t.Description,
			ParametersJsonSchema: schema,
		})
		byName[t.Name] = t
	}

	config := &genai.GenerateContentConfig{
		MaxOutputTokens: int32(req.MaxTokens),
	}
	if len(decls) > 0 {
		config.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
	}
	if req.System != "" {
		config.SystemInstruction = genai.NewContentFromText(req.System, genai.RoleUser)
	}
	if lvl, ok := geminiThinkingLevels[req.Effort]; ok {
		config.ThinkingConfig = &genai.ThinkingConfig{ThinkingLevel: lvl}
	}

	maxTurns := req.MaxTurns
	if maxTurns <= 0 {
		maxTurns = 20
	}
	for turn := 0; turn < maxTurns; turn++ {
		resp, err := g.client.Models.GenerateContent(ctx, req.Model, st.contents, config)
		if err != nil {
			return nil, err
		}
		if len(resp.Candidates) == 0 {
			if fb := resp.PromptFeedback; fb != nil && fb.BlockReason != "" {
				return nil, fmt.Errorf("prompt was blocked (%s)%s", fb.BlockReason, geminiSuffix(fb.BlockReasonMessage))
			}
			return nil, errors.New("gemini returned no candidates")
		}
		cand := resp.Candidates[0]

		var text strings.Builder
		var calls []*genai.FunctionCall
		if cand.Content != nil && len(cand.Content.Parts) > 0 {
			// Keep the model turn verbatim: thought parts and thought
			// signatures must be sent back for multi-turn function calling.
			content := cand.Content
			if content.Role == "" {
				c := *content
				c.Role = genai.RoleModel
				content = &c
			}
			st.contents = append(st.contents, content)
			for _, p := range content.Parts {
				switch {
				case p.FunctionCall != nil:
					calls = append(calls, p.FunctionCall)
				case p.Text != "" && !p.Thought:
					text.WriteString(p.Text)
				}
			}
		}
		if text.Len() > 0 {
			st.transcript = append(st.transcript, Turn{Role: "assistant", Text: text.String()})
			if req.OnEvent != nil && len(calls) > 0 {
				req.OnEvent(Event{Kind: EventText, Output: text.String()})
			}
		}

		switch cand.FinishReason {
		case genai.FinishReasonSafety, genai.FinishReasonRecitation, genai.FinishReasonLanguage,
			genai.FinishReasonBlocklist, genai.FinishReasonProhibitedContent, genai.FinishReasonSPII,
			genai.FinishReasonImageSafety, genai.FinishReasonImageProhibitedContent,
			genai.FinishReasonModelArmor:
			return nil, fmt.Errorf("model declined the request (%s)%s", cand.FinishReason, geminiSuffix(cand.FinishMessage))
		case genai.FinishReasonMalformedFunctionCall, genai.FinishReasonUnexpectedToolCall,
			genai.FinishReasonTooManyToolCalls, genai.FinishReasonMissingThoughtSignature,
			genai.FinishReasonMalformedResponse:
			return nil, fmt.Errorf("model stopped (%s)%s", cand.FinishReason, geminiSuffix(cand.FinishMessage))
		case genai.FinishReasonMaxTokens:
			if len(calls) > 0 || text.Len() == 0 {
				return nil, fmt.Errorf("response hit max_tokens (%d); raise max_tokens on the agent", req.MaxTokens)
			}
		}
		if len(calls) == 0 {
			return &Result{Text: text.String(), State: &st, Transcript: st.transcript}, nil
		}

		// Run all function calls concurrently and return every response
		// in a single user content.
		parts := make([]*genai.Part, len(calls))
		var wg sync.WaitGroup
		for i, call := range calls {
			wg.Go(func() {
				args := call.Args
				if args == nil {
					args = map[string]any{}
				}
				input, err := json.Marshal(args)
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolCall, Tool: call.Name, Input: string(input)})
				}
				out, isErr := "INVALID_JSON: tool input could not be encoded", true
				if err == nil {
					out, isErr = runTool(ctx, byName, call.Name, input)
				}
				if req.OnEvent != nil {
					req.OnEvent(Event{Kind: EventToolResult, Tool: call.Name, Output: out, IsError: isErr})
				}
				key := "output"
				if isErr {
					key = "error"
				}
				parts[i] = &genai.Part{FunctionResponse: &genai.FunctionResponse{
					ID:       call.ID,
					Name:     call.Name,
					Response: map[string]any{key: out},
				}}
			})
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		st.contents = append(st.contents, genai.NewContentFromParts(parts, genai.RoleUser))
	}
	return nil, fmt.Errorf("agent exceeded max_turns (%d)", maxTurns)
}

func geminiSuffix(msg string) string {
	if msg == "" {
		return ""
	}
	return ": " + msg
}
