// Package httpapi provides mock tool executor for testing.
package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"demo-harness/internal/agent"
)

// MockToolExecutor is a tool executor with optional delay.
type MockToolExecutor struct {
	name  string
	delay time.Duration
	fail  bool
}

// NewMockToolExecutor creates a new mock tool executor.
func NewMockToolExecutor(name string, delay time.Duration, fail bool) *MockToolExecutor {
	return &MockToolExecutor{name: name, delay: delay, fail: fail}
}

// Execute implements agent.ToolExecutor.
func (e *MockToolExecutor) Execute(ctx context.Context, call agent.ToolCall) (agent.ToolResult, error) {
	if e.delay > 0 {
		select {
		case <-ctx.Done():
			return agent.ToolResult{}, ctx.Err()
		case <-time.After(e.delay):
		}
	}

	if e.fail {
		return agent.ToolResult{}, fmt.Errorf("tool %s failed", e.name)
	}

	var args struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(call.Arguments, &args); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid arguments: %v", err),
		}, nil
	}

	return agent.ToolResult{
		ToolCallID: call.ID,
		Content:    fmt.Sprintf("Result from %s: %s", e.name, args.Message),
	}, nil
}