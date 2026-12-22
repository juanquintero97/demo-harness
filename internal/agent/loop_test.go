// Package agent tests the agent loop with various scenarios.
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAgentLoop_SimpleConversation(t *testing.T) {
	// Setup: a mock provider that responds once with a final message (no tool calls)
	responses := []Message{
		{Role: RoleAssistant, Content: "Hello! How can I help you?"},
	}
	mock := NewMockProvider(responses)

	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{},
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Hi there"},
	}

	result, err := AgentLoop(ctx, config, initialMessages)
	if err != nil {
		t.Fatalf("AgentLoop returned error: %v", err)
	}

	// Verify the conversation flow
	if len(result) != 2 {
		t.Fatalf("Expected 2 messages (user + assistant), got %d", len(result))
	}

	if result[0].Role != RoleUser || result[0].Content != "Hi there" {
		t.Errorf("First message mismatch: got %+v", result[0])
	}

	if result[1].Role != RoleAssistant || result[1].Content != "Hello! How can I help you?" {
		t.Errorf("Second message mismatch: got %+v", result[1])
	}

	if mock.CallCount() != 1 {
		t.Errorf("Expected 1 provider call, got %d", mock.CallCount())
	}
}

func TestAgentLoop_WithToolCall(t *testing.T) {
	// Setup: mock provider that first requests a tool, then gives final answer
	toolCallID := "call_123"
	toolCall := ToolCall{
		ID:   toolCallID,
		Name: "echo",
		Arguments: json.RawMessage(`{"message":"hello world"}`),
	}

	responses := []Message{
		{Role: RoleAssistant, Content: "I'll echo that for you", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Done! The echo returned: Echo: hello world"},
	}
	mock := NewMockProvider(responses)

	echoTool := &EchoToolExecutor{}
	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{"echo": echoTool},
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Please echo 'hello world'"},
	}

	result, err := AgentLoop(ctx, config, initialMessages)
	if err != nil {
		t.Fatalf("AgentLoop returned error: %v", err)
	}

	// Should have: user, assistant(with tool call), tool result, assistant(final)
	if len(result) != 4 {
		t.Fatalf("Expected 4 messages, got %d: %+v", len(result), result)
	}

	// Verify tool result message
	if result[2].Role != RoleTool {
		t.Errorf("Expected tool message at index 2, got %+v", result[2])
	}
	if result[2].ToolCallID != toolCallID {
		t.Errorf("Expected tool_call_id %s, got %s", toolCallID, result[2].ToolCallID)
	}

	if mock.CallCount() != 2 {
		t.Errorf("Expected 2 provider calls, got %d", mock.CallCount())
	}
}

func TestAgentLoop_MaxIterationsLimit(t *testing.T) {
	// Setup: mock that always requests a tool, never finishes
	toolCall := ToolCall{
		ID:   "call_1",
		Name: "echo",
		Arguments: json.RawMessage(`{"message":"test"}`),
	}

	responses := []Message{
		{Role: RoleAssistant, Content: "Calling tool", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Calling tool again", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Calling tool again", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Calling tool again", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Calling tool again", ToolCalls: []ToolCall{toolCall}},
	}
	mock := NewMockProvider(responses)

	echoTool := &EchoToolExecutor{}
	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 3, // Limit to 3 iterations
		Tools:        map[string]ToolExecutor{"echo": echoTool},
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Start"},
	}

	_, err := AgentLoop(ctx, config, initialMessages)
	if err == nil {
		t.Fatal("Expected ErrMaxIterationsExceeded, got nil")
	}

	if !errors.Is(err, ErrMaxIterationsExceeded) {
		t.Errorf("Expected ErrMaxIterationsExceeded, got %v", err)
	}

	// Should have called provider 3 times (max iterations)
	if mock.CallCount() != 3 {
		t.Errorf("Expected 3 provider calls (max iterations), got %d", mock.CallCount())
	}
}

func TestAgentLoop_ContextCancellation(t *testing.T) {
	// Setup: mock with a slow response (we'll cancel before it returns)
	responses := []Message{
		{Role: RoleAssistant, Content: "This should not be returned"},
	}
	mock := NewMockProvider(responses)

	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{},
	}

	// Create a context that cancels immediately
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel right away

	initialMessages := []Message{
		{Role: RoleUser, Content: "Hi"},
	}

	_, err := AgentLoop(ctx, config, initialMessages)
	if err == nil {
		t.Fatal("Expected context cancellation error, got nil")
	}

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Expected context.Canceled, got %v", err)
	}
}

func TestAgentLoop_ProviderError(t *testing.T) {
	// Setup: mock that returns an error
	mock := NewMockProvider([]Message{})
	mock.SetError(errors.New("provider unavailable"))

	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{},
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Hi"},
	}

	_, err := AgentLoop(ctx, config, initialMessages)
	if err == nil {
		t.Fatal("Expected provider error, got nil")
	}

	if err.Error() != "provider complete: provider unavailable" {
		t.Errorf("Unexpected error: %v", err)
	}
}

func TestAgentLoop_ToolNotFound(t *testing.T) {
	// Setup: mock requests a tool that doesn't exist
	toolCall := ToolCall{
		ID:   "call_1",
		Name: "nonexistent",
		Arguments: json.RawMessage(`{}`),
	}

	responses := []Message{
		{Role: RoleAssistant, Content: "Trying to call missing tool", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Tool not found, continuing"},
	}
	mock := NewMockProvider(responses)

	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{}, // No tools registered
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Use missing tool"},
	}

	result, err := AgentLoop(ctx, config, initialMessages)
	if err != nil {
		t.Fatalf("AgentLoop returned error: %v", err)
	}

	// Should have tool result with error
	foundToolError := false
	for _, msg := range result {
		if msg.Role == RoleTool && msg.ToolCallID == "call_1" && msg.Content != "" {
			foundToolError = true
			break
		}
	}
	if !foundToolError {
		t.Errorf("Expected tool error message for missing tool, got messages: %+v", result)
	}
}

func TestAgentLoop_ToolExecutionError(t *testing.T) {
	// Setup: mock requests a tool that fails
	toolCall := ToolCall{
		ID:   "call_1",
		Name: "fail",
		Arguments: json.RawMessage(`{}`),
	}

	responses := []Message{
		{Role: RoleAssistant, Content: "Calling failing tool", ToolCalls: []ToolCall{toolCall}},
		{Role: RoleAssistant, Content: "Tool failed, but I continue"},
	}
	mock := NewMockProvider(responses)

	failTool := &FailToolExecutor{}
	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{"fail": failTool},
	}

	ctx := context.Background()
	initialMessages := []Message{
		{Role: RoleUser, Content: "Use failing tool"},
	}

	result, err := AgentLoop(ctx, config, initialMessages)
	if err != nil {
		t.Fatalf("AgentLoop returned error: %v", err)
	}

	// Should have tool result with error
	foundToolError := false
	for _, msg := range result {
		if msg.Role == RoleTool && msg.ToolCallID == "call_1" {
			foundToolError = true
			// The error should be in the message content (since Error field is not exposed in Message)
			// New behavior: errors are prefixed with "error: " so the model can see them
			if msg.Content != "error: tool execution failed intentionally" {
				t.Errorf("Expected tool error content with prefix, got: %s", msg.Content)
			}
			break
		}
	}
	if !foundToolError {
		t.Errorf("Expected tool error message, got messages: %+v", result)
	}
}

func TestAgentLoop_ContextTimeout(t *testing.T) {
	// Setup: mock with responses
	responses := []Message{
		{Role: RoleAssistant, Content: "Hello"},
	}
	mock := NewMockProvider(responses)

	config := AgentLoopConfig{
		Provider:     mock,
		MaxIterations: 5,
		Tools:        map[string]ToolExecutor{},
	}

	// Context with very short deadline
	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()

	// Wait a bit to ensure timeout fires
	time.Sleep(10 * time.Millisecond)

	initialMessages := []Message{
		{Role: RoleUser, Content: "Hi"},
	}

	_, err := AgentLoop(ctx, config, initialMessages)
	if err == nil {
		t.Fatal("Expected context deadline exceeded, got nil")
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Expected context.DeadlineExceeded, got %v", err)
	}
}

func TestAgentLoop_ToolErrorVisibleToModel(t *testing.T) {
	// Mock provider that returns a tool call; the tool executor fails
	mock := NewMockProvider([]Message{
		{
			Role: RoleAssistant,
			Content: "Let me try",
			ToolCalls: []ToolCall{
				{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path": "../etc/passwd"}`)},
			},
		},
		{
			Role:    RoleAssistant,
			Content: "Done",
		},
	})

	config := AgentLoopConfig{
		Provider: mock,
		MaxIterations: 5,
		Tools: map[string]ToolExecutor{
			"read_file": &failingToolExecutor{},
		},
	}

	result, err := AgentLoop(context.Background(), config, []Message{
		{Role: RoleUser, Content: "test"},
	})
	if err != nil {
		t.Fatalf("AgentLoop returned error: %v", err)
	}

	for _, msg := range result {
		if msg.Role == RoleTool && msg.ToolCallID == "c1" {
			if !strings.HasPrefix(msg.Content, "error:") {
				t.Errorf("Expected message to start with 'error:', got: %s", msg.Content)
			}
			if !strings.Contains(msg.Content, "path traversal") {
				t.Errorf("Expected error to contain path traversal message, got: %s", msg.Content)
			}
			return
		}
	}
	t.Fatalf("Tool message not found in result: %+v", result)
}

// failingToolExecutor is a tool executor that always fails
type failingToolExecutor struct{}

func (f *failingToolExecutor) Execute(ctx context.Context, call ToolCall) (ToolResult, error) {
	return ToolResult{
		ToolCallID: call.ID,
		Error: "path traversal not allowed",
	}, nil
}
