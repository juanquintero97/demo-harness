// Package openaicompat tests the OpenAI-compatible provider.
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

const testKey = "sk-test-123"

var userHello = []agent.Message{{Role: agent.RoleUser, Content: "hola"}}

func newTestProvider(t *testing.T, h http.HandlerFunc, specs []ToolSpec) *Provider {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	p, err := New(Config{
		BaseURL:        srv.URL,
		APIKey:         Secret(testKey),
		Model:          "test-model",
		MaxRetries:     2,
		RetryBaseDelay: time.Millisecond,
		Timeout:        2 * time.Second,
	}, specs)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func reply(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write fake response: %v", err)
	}
}

const okBody = `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`

func TestCompleteParsesTextResponse(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testKey {
			t.Errorf("incorrect Authorization header")
		}
		reply(t, w, http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":"hola, soy el modelo"}}]}`)
	}, nil)

	got, err := p.Complete(context.Background(), userHello)
	if err != nil {
		t.Fatal(err)
	}
	if got.Role != agent.RoleAssistant || got.Content != "hola, soy el modelo" || len(got.ToolCalls) != 0 {
		t.Errorf("message = %+v", got)
	}
}

func TestCompleteSendsToolsAndParsesToolCalls(t *testing.T) {
	spec := ToolSpec{
		Name:        "read_file",
		Description: "Lee un archivo",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
	}
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if len(req.Tools) != 1 || req.Tools[0].Type != "function" || req.Tools[0].Function.Name != "read_file" {
			t.Errorf("tools sent = %+v", req.Tools)
		}
		reply(t, w, http.StatusOK, `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]}}]}`)
	}, []ToolSpec{spec})

	got, err := p.Complete(context.Background(), userHello)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) != 1 {
		t.Fatalf("tool calls = %d, expected 1", len(got.ToolCalls))
	}
	tc := got.ToolCalls[0]
	if tc.ID != "call_1" || tc.Name != "read_file" || string(tc.Arguments) != `{"path":"a.txt"}` {
		t.Errorf("call = %+v", tc)
	}
}

func TestCompleteSerializesHistory(t *testing.T) {
	captured := make(chan chatRequest, 1)
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		var req chatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
		}
		captured <- req
		reply(t, w, http.StatusOK, okBody)
	}, nil)

	history := []agent.Message{
		{Role: agent.RoleUser, Content: "lee a.txt"},
		{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
			{ID: "c1", Name: "read_file", Arguments: json.RawMessage(`{"path":"a.txt"}`)},
		}},
		{Role: agent.RoleTool, ToolCallID: "c1", Content: "contenido"},
	}

	if _, err := p.Complete(context.Background(), history); err != nil {
		t.Fatal(err)
	}

	req := <-captured
	if len(req.Messages) != 3 {
		t.Fatalf("messages sent = %d, expected 3", len(req.Messages))
	}
	call := req.Messages[1].ToolCalls[0]
	if call.ID != "c1" || call.Type != "function" || call.Function.Arguments != `{"path":"a.txt"}` {
		t.Errorf("serialized call = %+v", call)
	}
	if m := req.Messages[2]; m.Role != "tool" || m.ToolCallID != "c1" || m.Content != "contenido" {
		t.Errorf("serialized tool message = %+v", m)
	}
}

func TestCompleteRetriesOn429ThenSucceeds(t *testing.T) {
	var attempts atomic.Int32
	p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		if attempts.Add(1) == 1 {
			w.Header().Set("Retry-After", "0")
			reply(t, w, http.StatusTooManyRequests, `{"error":"rate limit"}`)
			return
		}
		reply(t, w, http.StatusOK, okBody)
	}, nil)

	got, err := p.Complete(context.Background(), userHello)
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "ok" || attempts.Load() != 2 {
		t.Errorf("content = %q, attempts = %d; expected ok and 2", got.Content, attempts.Load())
	}
}

func TestCompleteDoesNotRetryOn400(t *testing.T) {
	var attempts atomic.Int32
	p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		reply(t, w, http.StatusBadRequest, `{"error":"bad request"}`)
	}, nil)

	_, err := p.Complete(context.Background(), userHello)

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusBadRequest {
		t.Fatalf("error = %v, expected APIError 400", err)
	}
	if attempts.Load() != 1 {
		t.Errorf("attempts = %d, expected 1", attempts.Load())
	}
}

func TestCompleteGivesUpAfterMaxRetries(t *testing.T) {
	var attempts atomic.Int32
	p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		attempts.Add(1)
		reply(t, w, http.StatusInternalServerError, `{"error":"internal error"}`)
	}, nil)

	_, err := p.Complete(context.Background(), userHello)

	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusInternalServerError {
		t.Fatalf("error = %v, expected wrapped APIError 500", err)
	}
	if attempts.Load() != 3 { // initial + 2 retries
		t.Errorf("attempts = %d, expected 3", attempts.Load())
	}
}

func TestCompleteHonorsContext(t *testing.T) {
	// This test verifies that when the client context is cancelled,
	// the provider cancels the HTTP request and returns the context error.
	// Use a longer timeout so the request has time to be sent.
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
			// Client cancelled - write response so httptest can close cleanly
			w.WriteHeader(http.StatusRequestTimeout)
			return
		case <-time.After(2 * time.Second):
			// If we get here, the test will hang - but timeout should fire first
		}
	}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	_, err := p.Complete(ctx, userHello)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, expected context.DeadlineExceeded", err)
	}
}

func TestCompleteRejectsEmptyChoices(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(t, w, http.StatusOK, `{"choices":[]}`)
	}, nil)

	_, err := p.Complete(context.Background(), userHello)

	if !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("error = %v, expected ErrEmptyResponse", err)
	}
}

func TestAPIKeyNeverLeaks(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, _ *http.Request) {
		reply(t, w, http.StatusUnauthorized, `{"error":"invalid key"}`)
	}, nil)

	_, err := p.Complete(context.Background(), userHello)
	if err == nil {
		t.Fatal("expected error for invalid key")
	}

	var logs bytes.Buffer
	slog.New(slog.NewJSONHandler(&logs, nil)).Info("config", "config", p.cfg)
	cfgJSON, mErr := json.Marshal(p.cfg)
	if mErr != nil {
		t.Fatal(mErr)
	}

	outputs := map[string]string{
		"error":     err.Error(),
		"fmt %+v":   fmt.Sprintf("%+v", p.cfg),
		"json":      string(cfgJSON),
		"slog json": logs.String(),
	}
	for name, out := range outputs {
		if strings.Contains(out, testKey) {
			t.Errorf("%s leaks the key: %s", name, out)
		}
	}
}

func TestNewValidatesConfig(t *testing.T) {
	cases := map[string]Config{
		"missing url":    {APIKey: "k", Model: "m"},
		"missing key":    {BaseURL: "http://x", Model: "m"},
		"missing model":  {BaseURL: "http://x", APIKey: "k"},
	}
	for name, cfg := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := New(cfg, nil); !errors.Is(err, ErrMissingConfig) {
				t.Errorf("error = %v, expected ErrMissingConfig", err)
			}
		})
	}
}

func TestCompleteStreamParsesContent(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Accept") != "text/event-stream" {
			t.Errorf("missing Accept header")
		}
		// Simulate streaming response
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		
		chunks := []string{
			`{"choices":[{"delta":{"content":"Hola"},"finish_reason":null}]}`,
			`{"choices":[{"delta":{"content":" mundo"},"finish_reason":null}]}`,
			`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
			"[DONE]",
		}
		for _, chunk := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}, nil)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msgCh, errCh := p.CompleteStream(ctx, userHello)

	var received []string
	for {
		select {
		case msg, ok := <-msgCh:
			if !ok {
				if len(received) != 2 {
					t.Errorf("expected 2 content chunks, got %d: %v", len(received), received)
				}
				return
			}
			received = append(received, msg.Content)
		case err := <-errCh:
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			return
		}
	}
}

func TestCompleteStreamParsesToolCalls(t *testing.T) {
	spec := ToolSpec{
		Name:        "read_file",
		Description: "Lee un archivo",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"path":{"type":"string"}},"required":["path"]}`),
	}
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		
		chunks := []string{
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\""}}]}}]}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"path"}}}]}]}"}`,
			`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"\":\"a.txt\"}"}}]}}]}`,
			`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
			"[DONE]",
		}
		for _, chunk := range chunks {
			_, _ = fmt.Fprintf(w, "data: %s\n\n", chunk)
			w.(http.Flusher).Flush()
			time.Sleep(10 * time.Millisecond)
		}
	}, []ToolSpec{spec})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	msgCh, errCh := p.CompleteStream(ctx, userHello)

	var finalMsg *agent.Message
	for {
		select {
		case msg, ok := <-msgCh:
			if !ok {
				if finalMsg == nil || len(finalMsg.ToolCalls) != 1 {
					t.Fatalf("expected final message with 1 tool call, got %+v", finalMsg)
				}
				tc := finalMsg.ToolCalls[0]
				if tc.ID != "call_1" || tc.Name != "read_file" || string(tc.Arguments) != `{"path":"a.txt"}` {
					t.Errorf("tool call = %+v", tc)
				}
				return
			}
			if len(msg.ToolCalls) > 0 {
				finalMsg = &msg
			}
		case err := <-errCh:
			if err != nil {
				t.Fatalf("stream error: %v", err)
			}
			return
		}
	}
}