// Package server tests the SSE server.
package server

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"demo-harness/internal/agent"
	"log/slog"
)

func TestSSEServer_Health(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&discardWriter{}, nil))
	agentSvc := NewAgentService(nil, nil, 10, logger)
	srv := NewSSEServer(":0", agentSvc, logger)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/health")
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200, got %d", resp.StatusCode)
	}

	var result map[string]string
	json.NewDecoder(resp.Body).Decode(&result)
	if result["status"] != "ok" {
		t.Errorf("Expected status ok, got %v", result)
	}
}

func TestSSEServer_Chat_Simple(t *testing.T) {
	// Provider that returns a simple response
	provider := NewStreamingMockProvider(
		[]agent.Message{{Role: agent.RoleAssistant, Content: "Hello!"}},
		0, false,
	)

	logger := slog.New(slog.NewTextHandler(&discardWriter{}, nil))
	agentSvc := NewAgentService(provider, nil, 10, logger)
	srv := NewSSEServer(":0", agentSvc, logger)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	reqBody := `{"messages":[{"role":"user","content":"Hi"}]}`
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200, got %d", resp.StatusCode)
	}

	contentType := resp.Header.Get("Content-Type")
	if !strings.Contains(contentType, "text/event-stream") {
		t.Errorf("Expected text/event-stream, got %s", contentType)
	}

	// Read SSE events
	events := readSSEEvents(resp.Body)
	if len(events) < 2 {
		t.Fatalf("Expected at least 2 events, got %d: %v", len(events), events)
	}

	// First event should be connected
	if events[0].Event != "connected" {
		t.Errorf("First event should be connected, got %s", events[0].Event)
	}

	// Should have message event
	foundMessage := false
	for _, e := range events {
		if e.Event == "message" {
			foundMessage = true
			var msg agent.Message
			json.Unmarshal([]byte(e.Data), &msg)
			if msg.Content != "Hello!" {
				t.Errorf("Expected 'Hello!', got %s", msg.Content)
			}
		}
	}
	if !foundMessage {
		t.Error("Expected message event")
	}

	// Should have done event
	foundDone := false
	for _, e := range events {
		if e.Event == "done" {
			foundDone = true
		}
	}
	if !foundDone {
		t.Error("Expected done event")
	}
}

func TestSSEServer_Chat_WithTool(t *testing.T) {
	toolCallID := "call_1"
	toolCall := agent.ToolCall{
		ID:   toolCallID,
		Name: "echo",
		Arguments: json.RawMessage(`{"message":"test"}`),
	}

	provider := NewStreamingMockProvider(
		[]agent.Message{
			{Role: agent.RoleAssistant, Content: "I'll echo that", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Done"},
		},
		0, false,
	)

	echoTool := NewMockToolExecutor("echo", 0, false)
	agentSvc := NewAgentService(provider, map[string]agent.ToolExecutor{"echo": echoTool}, 10, nil)
	srv := NewSSEServer(":0", agentSvc, nil)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	reqBody := `{"messages":[{"role":"user","content":"Echo test"}]}`
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	events := readSSEEvents(resp.Body)

	// Should have: connected, message (with tool call), tool_call, tool_result, message, done
	eventTypes := make([]string, len(events))
	for i, e := range events {
		eventTypes[i] = e.Event
	}
	t.Logf("Events: %v", eventTypes)

	// Check for tool_call event
	foundToolCall := false
	for _, e := range events {
		if e.Event == "tool_call" {
			foundToolCall = true
			var tc agent.ToolCall
			json.Unmarshal([]byte(e.Data), &tc)
			if tc.Name != "echo" {
				t.Errorf("Expected tool echo, got %s", tc.Name)
			}
		}
	}
	if !foundToolCall {
		t.Error("Expected tool_call event")
	}

	// Check for tool_result event
	foundToolResult := false
	for _, e := range events {
		if e.Event == "tool_result" {
			foundToolResult = true
			var tr agent.ToolResult
			json.Unmarshal([]byte(e.Data), &tr)
			if !strings.Contains(tr.Content, "test") {
				t.Errorf("Expected tool result to contain 'test', got %s", tr.Content)
			}
		}
	}
	if !foundToolResult {
		t.Error("Expected tool_result event")
	}
}

func TestSSEServer_Chat_ClientDisconnect(t *testing.T) {
	provider := NewStreamingMockProvider(
		[]agent.Message{{Role: agent.RoleAssistant, Content: "Hello!"}},
		100*time.Millisecond, // Slow response
		false,
	)

	logger := slog.New(slog.NewTextHandler(&discardWriter{}, nil))
	agentSvc := NewAgentService(provider, nil, 10, logger)
	srv := NewSSEServer(":0", agentSvc, logger)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	reqBody := `{"messages":[{"role":"user","content":"Hi"}]}`
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}

	// Read just the first event then close
	buf := make([]byte, 1024)
	n, _ := resp.Body.Read(buf)
	t.Logf("Read %d bytes: %s", n, string(buf[:n]))
	resp.Body.Close()

	// Give server time to detect disconnect
	time.Sleep(50 * time.Millisecond)

	// Provider should have been called but cancelled
	if provider.CallCount() == 0 {
		t.Error("Provider should have been called")
	}
}

func TestSSEServer_MaxIterations(t *testing.T) {
	toolCall := agent.ToolCall{
		ID:   "call_1",
		Name: "echo",
		Arguments: json.RawMessage(`{"message":"test"}`),
	}

	// Provider that always requests a tool
	provider := NewStreamingMockProvider(
		[]agent.Message{
			{Role: agent.RoleAssistant, Content: "Calling tool", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Calling tool", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Calling tool", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Calling tool", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Calling tool", ToolCalls: []agent.ToolCall{toolCall}},
		},
		0, false,
	)

	echoTool := NewMockToolExecutor("echo", 0, false)
	agentSvc := NewAgentService(provider, map[string]agent.ToolExecutor{"echo": echoTool}, 3, nil) // Max 3 iterations
	srv := NewSSEServer(":0", agentSvc, nil)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	reqBody := `{"messages":[{"role":"user","content":"Start"}]}`
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	events := readSSEEvents(resp.Body)

	// Should have error event for max iterations
	foundError := false
	for _, e := range events {
		if e.Event == "error" && strings.Contains(e.Data, "max iterations") {
			foundError = true
		}
	}
	if !foundError {
		t.Error("Expected error event for max iterations")
		t.Logf("Events: %v", events)
	}
}

func TestSSEServer_InvalidRequest(t *testing.T) {
	provider := NewStreamingMockProvider(nil, 0, false)
	logger := slog.New(slog.NewTextHandler(&discardWriter{}, nil))
	agentSvc := NewAgentService(provider, nil, 10, logger)
	srv := NewSSEServer(":0", agentSvc, logger)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	// Empty messages
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(`{"messages":[]}`))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("Expected 400, got %d", resp.StatusCode)
	}

	// Invalid JSON
	resp, err = http.Post(ts.URL+"/chat", "application/json", strings.NewReader(`{invalid`))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("Expected 400 for invalid JSON, got %d", resp.StatusCode)
	}
}

func TestSSEServer_ToolNotFound(t *testing.T) {
	toolCall := agent.ToolCall{
		ID:   "call_1",
		Name: "nonexistent",
		Arguments: json.RawMessage(`{}`),
	}

	provider := NewStreamingMockProvider(
		[]agent.Message{
			{Role: agent.RoleAssistant, Content: "Trying missing tool", ToolCalls: []agent.ToolCall{toolCall}},
			{Role: agent.RoleAssistant, Content: "Tool not found"},
		},
		0, false,
	)

	agentSvc := NewAgentService(provider, map[string]agent.ToolExecutor{}, 10, nil)
	srv := NewSSEServer(":0", agentSvc, nil)
	ts := httptest.NewServer(srv.server.Handler)
	defer ts.Close()

	reqBody := `{"messages":[{"role":"user","content":"Use missing tool"}]}`
	resp, err := http.Post(ts.URL+"/chat", "application/json", strings.NewReader(reqBody))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	events := readSSEEvents(resp.Body)

	// Should have tool_result with error
	foundToolError := false
	for _, e := range events {
		if e.Event == "tool_result" {
			var tr agent.ToolResult
			json.Unmarshal([]byte(e.Data), &tr)
			if strings.Contains(tr.Content, "not found") {
				foundToolError = true
			}
		}
	}
	if !foundToolError {
		t.Error("Expected tool_result with not found error")
		t.Logf("Events: %v", events)
	}
}

func readSSEEvents(body io.Reader) []SSEEvent {
	scanner := bufio.NewScanner(body)
	var events []SSEEvent
	var currentEvent SSEEvent

	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			// Empty line = end of event
			if currentEvent.Data != "" || currentEvent.Event != "" {
				events = append(events, currentEvent)
				currentEvent = SSEEvent{}
			}
			continue
		}

		if strings.HasPrefix(line, "event: ") {
			currentEvent.Event = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			currentEvent.Data = strings.TrimPrefix(line, "data: ")
		} else if strings.HasPrefix(line, "id: ") {
			currentEvent.ID = strings.TrimPrefix(line, "id: ")
		}
	}

	// Don't forget last event if no trailing newline
	if currentEvent.Data != "" || currentEvent.Event != "" {
		events = append(events, currentEvent)
	}

	return events
}

type discardWriter struct{}

func (d *discardWriter) Write(p []byte) (n int, err error) {
	return len(p), nil
}