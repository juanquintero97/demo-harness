// Package httpapi tests the HTTP server with SSE streaming.
package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"demo-harness/internal/agent"
)

// --- Test Helpers ---

type providerFunc func(ctx context.Context, history []agent.Message) (agent.Message, error)

func (f providerFunc) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	return f(ctx, history)
}

// testRunner wraps AgentRunner to intercept messages for testing
type testRunner struct {
	*AgentRunner
}

func newTestRunner(p agent.Provider) *testRunner {
	return &testRunner{
		AgentRunner: NewAgentRunner(p, map[string]agent.ToolExecutor{"echo": NewMockToolExecutor("echo", 0, false)}, 10, nil),
	}
}

func newServer(p agent.Provider) *Server {
	runner := newTestRunner(p)
	factory := func(onMessage func(agent.Message)) *AgentRunner {
		// The AgentRunner already takes onMessage in its Run method
		return runner.AgentRunner
	}
	return NewServer(ServerConfig{
		NewAgent: factory,
		Logger:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
}

func startServer(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type sseEvent struct {
	Name string
	Data string
}

func readEvent(r *bufio.Reader) (sseEvent, error) {
	var ev sseEvent
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return ev, err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if ev.Name != "" {
				return ev, nil
			}
		case strings.HasPrefix(line, "event: "):
			ev.Name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			ev.Data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func postChat(ctx context.Context, t *testing.T, baseURL, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/chat", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Logf("close body: %v", err)
		}
	})
	return resp
}

// --- Tests ---

func TestChatStreamsEventsIncrementally(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})

	p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
		if calls.Add(1) == 1 {
			return agent.Message{
				Role: agent.RoleAssistant,
				ToolCalls: []agent.ToolCall{
					{ID: "c1", Name: "echo", Arguments: json.RawMessage(`{"message":"hola"}`)},
				},
			}, nil
		}
		select {
		case <-gate:
			return agent.Message{Role: agent.RoleAssistant, Content: "listo"}, nil
		case <-ctx.Done():
			return agent.Message{}, ctx.Err()
		}
	})

	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, expected text/event-stream", ct)
	}

	r := bufio.NewReader(resp.Body)

	// These events must arrive BEFORE releasing the gate: proves streaming.
	// Event 1: message with role assistant (has tool calls)
	ev, err := readEvent(r)
	if err != nil {
		t.Fatalf("reading event 1: %v", err)
	}
	var msg messageEvent
	if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "message" || msg.Role != "assistant" {
		t.Fatalf("event 1 = %s %+v, expected message with role assistant", ev.Name, msg)
	}

	// Event 2: tool_call event (not message with role tool)
	ev, err = readEvent(r)
	if err != nil {
		t.Fatalf("reading event 2: %v", err)
	}
	if ev.Name != "tool_call" {
		t.Fatalf("event 2 = %s, expected tool_call", ev.Name)
	}

	close(gate)

	// Event 3: message with role tool (tool result)
	ev, err = readEvent(r)
	if err != nil {
		t.Fatalf("reading event 3: %v", err)
	}
	if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "message" || msg.Role != "tool" {
		t.Fatalf("event 3 = %s %+v, expected message with role tool", ev.Name, msg)
	}

	// Event 4: message with role assistant (final response)
	ev, err = readEvent(r)
	if err != nil {
		t.Fatalf("reading event 4: %v", err)
	}
	if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
		t.Fatal(err)
	}
	if ev.Name != "message" || msg.Role != "assistant" || !strings.Contains(ev.Data, "listo") {
		t.Fatalf("event 4 = %s %+v, expected message with role assistant containing 'listo'", ev.Name, msg)
	}

	// Event 5: done
	done, err := readEvent(r)
	if err != nil {
		t.Fatal(err)
	}
	if done.Name != "done" {
		t.Errorf("last event = %q, expected done", done.Name)
	}
}

func TestChatCancelsAgentWhenClientDisconnects(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)

	p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return agent.Message{}, ctx.Err()
	})

	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("agent did not start")
	}

	cancel() // client disconnects

	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("agent stopped with %v, expected context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("agent kept working after client disconnect")
	}
}

func TestChatErrorEventDoesNotLeakDetails(t *testing.T) {
	p := providerFunc(func(context.Context, []agent.Message) (agent.Message, error) {
		return agent.Message{}, errors.New("internal secret key sk-12345")
	})

	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)

	ev, err := readEvent(bufio.NewReader(resp.Body))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Name != "error" {
		t.Fatalf("event = %q, expected error", ev.Name)
	}
	if strings.Contains(ev.Data, "sk-12345") {
		t.Errorf("error event leaks internal details: %s", ev.Data)
	}
	if !strings.Contains(ev.Data, `"internal"`) {
		t.Errorf("error event = %s, expected code internal", ev.Data)
	}
}

func TestChatRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"invalid json", `{"prompt":`},
		{"empty messages", `{"messages":[]}`},
		{"unknown field", `{"messages":[{"role":"user","content":"hola"}],"extra":1}`},
		{"body too large", `{"messages":[{"role":"user","content":"` + strings.Repeat("x", 200) + `"}]}`},
	}

	s := newServer(providerFunc(func(context.Context, []agent.Message) (agent.Message, error) {
		t.Error("agent should not run with invalid request")
		return agent.Message{}, errors.New("should not be called")
	}))
	s.config.MaxBody = 64
	h := s.Handler()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("status = %d, expected 400", rec.Code)
			}
		})
	}
}

func TestHealthz(t *testing.T) {
	rec := httptest.NewRecorder()
	newServer(nil).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "ok") {
		t.Errorf("response = %d %q, expected 200 with ok", rec.Code, rec.Body.String())
	}
}

// Test that middleware Unwrap works for ResponseController
func TestMiddlewareUnwrap(t *testing.T) {
	p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
		return agent.Message{Role: agent.RoleAssistant, Content: "ok"}, nil
	})

	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)

	// Should get SSE events without error
	events := 0
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "event: ") {
			events++
		}
	}
	if events < 2 {
		t.Errorf("expected at least 2 events, got %d", events)
	}
}