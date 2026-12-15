// Package server provides a mock provider for the SSE server demo.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"demo-harness/internal/agent"
)

// StreamingMockProvider is a mock provider that can stream responses.
type StreamingMockProvider struct {
	mu           sync.Mutex
	responses    []agent.Message
	callCount    int
	delay        time.Duration
	streamChunks bool
}

// NewStreamingMockProvider creates a new streaming mock provider.
func NewStreamingMockProvider(responses []agent.Message, delay time.Duration, streamChunks bool) *StreamingMockProvider {
	return &StreamingMockProvider{
		responses:    responses,
		delay:        delay,
		streamChunks: streamChunks,
	}
}

// Complete implements agent.Provider.
func (m *StreamingMockProvider) Complete(ctx context.Context, messages []agent.Message) (agent.Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	select {
	case <-ctx.Done():
		return agent.Message{}, ctx.Err()
	default:
	}

	if m.callCount >= len(m.responses) {
		return agent.Message{}, fmt.Errorf("no more responses")
	}

	resp := m.responses[m.callCount]
	m.callCount++

	// Simulate delay
	if m.delay > 0 {
		select {
		case <-ctx.Done():
			return agent.Message{}, ctx.Err()
		case <-time.After(m.delay):
		}
	}

	return resp, nil
}

// CallCount returns the number of calls.
func (m *StreamingMockProvider) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callCount
}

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
	json.Unmarshal(call.Arguments, &args)

	return agent.ToolResult{
		ToolCallID: call.ID,
		Content:    fmt.Sprintf("Result from %s: %s", e.name, args.Message),
	}, nil
}