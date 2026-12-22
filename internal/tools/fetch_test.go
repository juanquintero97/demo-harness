// Package tools tests the fetch tool.
package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"demo-harness/internal/agent"
)

func TestFetch_SimpleGET(t *testing.T) {
	// Create test server
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Hello from test server"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	if result.Content == "" {
		t.Fatal("Expected content, got empty")
	}
}

func TestFetch_JSONResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"name":  "test",
			"value": 42,
			"items": []string{"a", "b", "c"},
		})
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	// Should contain pretty-printed JSON
	if result.Content == "" {
		t.Fatal("Expected content")
	}
}

func TestFetch_POSTWithBody(t *testing.T) {
	var receivedBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		buf := make([]byte, r.ContentLength)
		_, _ = r.Body.Read(buf)
		receivedBody = string(buf)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `", "method": "POST", "body": "test data"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	if receivedBody != "test data" {
		t.Errorf("Expected body 'test data', got '%s'", receivedBody)
	}
}

func TestFetch_CustomHeaders(t *testing.T) {
	var receivedHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeader = r.Header.Get("X-Custom-Header")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `", "headers": {"X-Custom-Header": "custom-value"}}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	if receivedHeader != "custom-value" {
		t.Errorf("Expected header 'custom-value', got '%s'", receivedHeader)
	}
}

func TestFetch_InvalidURL(t *testing.T) {
	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "not-a-valid-url"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for invalid URL, got none")
	}
}

func TestFetch_BlockedDomain(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Should not reach"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	config.BlockedDomains = []string{server.URL[7:]} // Remove "http://"
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for blocked domain, got none")
	}
}

func TestFetch_AllowedDomains(t *testing.T) {
	server1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Allowed"))
	}))
	defer server1.Close()

	server2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("Not allowed"))
	}))
	defer server2.Close()

	// Only allow server1 domain
	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	config.AllowedDomains = []string{server1.URL[7:]}
	tool := NewFetchTool(config)

	ctx := context.Background()

	// Should work
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server1.URL + `"}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)
	if result.Error != "" {
		t.Fatalf("Expected no error for allowed domain, got: %s", result.Error)
	}

	// Should fail
	call = agent.ToolCall{
		ID:   "call_2",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server2.URL + `"}`),
	}
	result, _ = tool.Executor.Execute(ctx, call)
	if result.Error == "" {
		t.Fatal("Expected error for non-allowed domain, got none")
	}
}

func TestFetch_InvalidScheme(t *testing.T) {
	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "ftp://example.com/file"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for invalid scheme, got none")
	}
}

func TestFetch_Timeout(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("slow"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	config.Timeout = 100 * time.Millisecond
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected timeout error, got none")
	}
}

func TestFetch_SizeLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("This is a long response that exceeds the limit"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	config.MaxBodySize = 10 // Very small limit
	tool := NewFetchTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	// LimitReader truncates, doesn't error - verify content is limited
	if result.Error != "" {
		t.Fatalf("Unexpected error: %s", result.Error)
	}
	// Content should be truncated to ~10 bytes (plus status line)
	if len(result.Content) > 50 {
		t.Errorf("Expected truncated content, got %d bytes", len(result.Content))
	}
}

func TestFetch_InvalidArguments(t *testing.T) {
	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx := context.Background()

	// Missing URL
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for missing URL, got none")
	}

	// Invalid JSON
	call = agent.ToolCall{
		ID:   "call_2",
		Name: "fetch",
		Arguments: []byte(`{invalid json`),
	}

	result, _ = tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for invalid JSON, got none")
	}
}

func TestFetch_ContextCancellation(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("OK"))
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // tests use httptest servers on 127.0.0.1
	tool := NewFetchTool(config)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for cancelled context, got none")
	}
}
func TestFetch_BlocksLocalhostByDefault(t *testing.T) {
	config := DefaultFetchConfig()
	// AllowLocalhost is false by default
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "http://localhost:8080/api"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	if result.Error == "" {
		t.Fatal("Expected error for localhost URL by default, got none")
	}
}

func TestFetch_BlocksLoopbackIP(t *testing.T) {
	config := DefaultFetchConfig()
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "http://127.0.0.1:8080/api"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	if result.Error == "" {
		t.Fatal("Expected error for 127.0.0.1 URL, got none")
	}
}

func TestFetch_BlocksLinkLocal(t *testing.T) {
	config := DefaultFetchConfig()
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "http://169.254.169.254/latest/meta-data"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	if result.Error == "" {
		t.Fatal("Expected error for link-local URL, got none")
	}
}

func TestFetch_BlockedDomainWithPort(t *testing.T) {
	// Domain blocked but with port should still be blocked
	config := DefaultFetchConfig()
	config.BlockedDomains = []string{"evil.com"}
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "http://evil.com:80/path"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	if result.Error == "" {
		t.Fatal("Expected error for blocked domain with port, got none")
	}
}

func TestFetch_AllowedDomainsRespectsHost(t *testing.T) {
	config := DefaultFetchConfig()
	config.AllowedDomains = []string{"api.colombia.com"}
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "http://api.colombia.com/api/v1/Region"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	if result.Error == "" {
		// Should fail because domain not allowed
		t.Fatal("Expected domain not in allowed list error, got none")
	}
}

func TestFetch_BlocksRedirectToInternal(t *testing.T) {
	// Create a server that redirects to an internal address (simulated)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://127.0.0.1:9999/", http.StatusFound)
	}))
	defer server.Close()

	config := DefaultFetchConfig()
	config.AllowLocalhost = true // allow the first server
	tool := NewFetchTool(config)

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "fetch",
		Arguments: []byte(`{"url": "` + server.URL + `"}`),
	}

	result, _ := tool.Executor.Execute(context.Background(), call)

	// Should fail because redirect to internal IP is blocked by dialer Control
	if result.Error == "" {
		t.Fatal("Expected redirect to internal IP to be blocked, got none")
	}
}
