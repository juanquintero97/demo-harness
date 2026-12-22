// Package agent implements the core agent loop with a provider interface.
package agent

import (
	"context"
	"encoding/json"
)

// Role represents the role of a message in the conversation.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message represents a single message in the conversation history.
type Message struct {
	Role    Role            `json:"role"`
	Content string          `json:"content"`
	ToolCalls []ToolCall    `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
	Name    string          `json:"name,omitempty"`
}

// ToolCall represents a function call requested by the model.
type ToolCall struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

// ToolResult represents the result of a tool execution.
type ToolResult struct {
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
	Error      string `json:"error,omitempty"`
}

// ToolMessage converts a tool result into a message that the model can see.
// When the tool failed, the error is included in the content so the model
// can correct the tool call on its next iteration.
func ToolMessage(call ToolCall, result ToolResult) Message {
	content := result.Content
	if result.Error != "" {
		content = "error: " + result.Error
	}
	return Message{
		Role:       RoleTool,
		Content:    content,
		ToolCallID: call.ID,
	}
}

// Provider defines the interface for an LLM provider.
// The consumer (agent loop) defines this interface, keeping it small and focused.
type Provider interface {
	// Complete receives the conversation history and returns the model's response.
	// The context allows cancellation and timeouts.
	Complete(ctx context.Context, messages []Message) (Message, error)
}