// Package agent provides example tool executors for testing.
package agent

import (
	"context"
	"encoding/json"
	"fmt"
)

// EchoToolExecutor is a simple tool that echoes back its input.
type EchoToolExecutor struct{}

// Execute implements ToolExecutor.
func (e *EchoToolExecutor) Execute(ctx context.Context, call ToolCall) (ToolResult, error) {
	var args struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return ToolResult{}, fmt.Errorf("invalid arguments: %w", err)
	}

	return ToolResult{
		ToolCallID: call.ID,
		Content:    fmt.Sprintf("Echo: %s", args.Message),
	}, nil
}

// FailToolExecutor is a tool that always fails.
type FailToolExecutor struct{}

// Execute implements ToolExecutor.
func (e *FailToolExecutor) Execute(ctx context.Context, call ToolCall) (ToolResult, error) {
	return ToolResult{}, fmt.Errorf("tool execution failed intentionally")
}