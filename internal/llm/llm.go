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

// Package llm defines the model provider interface used by alang agents.
package llm

import (
	"context"
	"encoding/json"
)

// DefaultModel is used when an agent doesn't specify a model.
const DefaultModel = "claude-opus-5"

// Models are the models the alang command and the playground allow.
var Models = []string{DefaultModel, "gemini-4-hydrogen", "gemini-4-neon"}

// Tool is a function the model may call.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any // JSON schema of the input object
	Run         func(ctx context.Context, input json.RawMessage) (string, error)
}

// Turn is a provider-neutral view of a conversation turn, for display.
type Turn struct {
	Role string // "user" or "assistant"
	Text string
}

// EventKind classifies agent events.
type EventKind string

const (
	EventToolCall   EventKind = "tool_call"
	EventToolResult EventKind = "tool_result"
	EventText       EventKind = "text"
	EventStart      EventKind = "start" // an agent run began; Input is the prompt
	EventDone       EventKind = "done"  // an agent run ended; Output is the answer
)

// Event reports progress during a run.
type Event struct {
	Kind    EventKind
	Tool    string
	Input   string // tool input JSON
	Output  string // tool output or assistant text
	IsError bool
}

// Request describes one agent run: a prompt, optionally continuing an
// earlier conversation.
type Request struct {
	Model     string
	System    string
	Prompt    string
	Tools     []Tool
	MaxTokens int64
	MaxTurns  int    // maximum model calls in the tool loop
	Effort    string // "", "low", "medium", "high", "xhigh", "max"
	// State is the opaque conversation state returned by a previous run
	// (nil for a fresh conversation).
	State   any
	OnEvent func(Event)
}

// Result is the outcome of a run.
type Result struct {
	Text       string
	State      any    // pass back in Request.State to continue the conversation
	Transcript []Turn // the full conversation so far
}

// Provider runs an agent loop against a model.
type Provider interface {
	Run(ctx context.Context, req Request) (*Result, error)
}

// ProviderFunc adapts a function to the Provider interface.
type ProviderFunc func(ctx context.Context, req Request) (*Result, error)

func (f ProviderFunc) Run(ctx context.Context, req Request) (*Result, error) { return f(ctx, req) }
