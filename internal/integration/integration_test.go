// Package integration provides comprehensive tests using all PoC improvements together.
package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"demo-harness/internal/agent"
	"demo-harness/internal/httpapi"
	"demo-harness/internal/provider/openaicompat"
	"demo-harness/internal/subagent"
	"demo-harness/internal/tools"
)

// TestFullStack_RealProvider_AllTools tests the complete stack:
// - Real provider (openaicompat) with retries, Secret, streaming
// - All 3 tools (read_file, write_file, fetch)
// - Agent loop with full conversation history
// - Context cancellation, timeouts, error handling
func TestFullStack_RealProvider_AllTools(t *testing.T) {
	apiKey := os.Getenv("LLM_API_KEY")
	if apiKey == "" {
		t.Skip("LLM_API_KEY not set, skipping integration test with real provider")
	}

	baseURL := os.Getenv("LLM_BASE_URL")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = "openrouter/free"
	}

	// --- Setup Tools ---
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(".")
	registry.Register(tools.NewReadFileTool(readFileConfig))

	writeFileConfig := tools.DefaultWriteFileConfig(".")
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	fetchConfig := tools.DefaultFetchConfig()
	registry.Register(tools.NewFetchTool(fetchConfig))

	toolExecutors := make(map[string]agent.ToolExecutor)
	providerTools := make([]openaicompat.ToolSpec, 0, len(registry.List()))
	for _, def := range registry.List() {
		toolExecutors[def.Name] = def.Executor
		params, _ := json.Marshal(def.Parameters)
		providerTools = append(providerTools, openaicompat.ToolSpec{
			Name:        def.Name,
			Description: def.Description,
			Parameters:  params,
		})
	}

	// --- Setup Real Provider ---
	cfg := openaicompat.Config{
		BaseURL:        baseURL,
		APIKey:         openaicompat.Secret(apiKey),
		Model:          model,
		MaxRetries:     3,
		Timeout:        120 * time.Second,
		RetryBaseDelay: 1 * time.Second,
	}
	provider, err := openaicompat.New(cfg, providerTools)
	if err != nil {
		t.Fatalf("Failed to create provider: %v", err)
	}

	// --- Test 1: Agent Loop with Real Provider + All Tools ---
	t.Run("AgentLoop_RealProvider_AllTools", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
		defer cancel()

		agentConfig := agent.AgentLoopConfig{
			Provider:      provider,
			MaxIterations: 15,
			Tools:         toolExecutors,
		}

		// Complex multi-tool task
		conversation := []agent.Message{
			{
				Role: agent.RoleUser,
				Content: `Realiza estas 3 tareas:
1. Haz fetch a https://httpbin.org/get para obtener tu IP
2. Lee el archivo README.md
3. Escribe un archivo INTEGRATION_TEST.md con un resumen que incluya: tu IP, la primera línea del README, y timestamp actual`,
			},
		}

		result, err := agent.AgentLoop(ctx, agentConfig, conversation)
		if err != nil {
			t.Fatalf("AgentLoop failed: %v", err)
		}

		// Verify all tools were used
		toolCalls := 0
		hasFetch := false
		hasRead := false
		hasWrite := false
		for _, msg := range result {
			if len(msg.ToolCalls) > 0 {
				for _, tc := range msg.ToolCalls {
					toolCalls++
					switch tc.Name {
					case "fetch":
						hasFetch = true
					case "read_file":
						hasRead = true
					case "write_file":
						hasWrite = true
					}
				}
			}
		}

		if toolCalls < 3 {
			t.Errorf("Expected at least 3 tool calls, got %d", toolCalls)
		}
		if !hasFetch {
			t.Error("fetch tool not used")
		}
		if !hasRead {
			t.Error("read_file tool not used")
		}
		if !hasWrite {
			t.Error("write_file tool not used")
		}

		t.Logf("✅ AgentLoop completed with %d tool calls (fetch:%v read:%v write:%v)", toolCalls, hasFetch, hasRead, hasWrite)
	})

	// --- Test 2: Streaming with Real Provider ---
	t.Run("CompleteStream_RealProvider", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		msgCh, errCh := provider.CompleteStream(ctx, []agent.Message{
			{Role: agent.RoleUser, Content: "Cuenta del 1 al 5, un número por mensaje, sin texto extra"},
		})

		var received []string
		for {
			select {
			case msg, ok := <-msgCh:
				if !ok {
					if len(received) < 5 {
						t.Errorf("Expected at least 5 chunks, got %d: %v", len(received), received)
					}
					return
				}
				if msg.Content != "" {
					received = append(received, msg.Content)
					t.Logf("Stream chunk: %s", msg.Content)
				}
			case err := <-errCh:
				if err != nil {
					t.Fatalf("Stream error: %v", err)
				}
				return
			}
		}
	})

	// --- Test 3: Provider Retries (using httptest fake server) ---
	t.Run("Provider_RetriesOn429", func(t *testing.T) {
		var attempts atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if attempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":"rate limit"}`))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
		}))
		defer srv.Close()

		testCfg := openaicompat.Config{
			BaseURL:        srv.URL,
			APIKey:         openaicompat.Secret("test-key"),
			Model:          "test-model",
			MaxRetries:     3,
			Timeout:        10 * time.Second,
			RetryBaseDelay: 10 * time.Millisecond,
		}
		testProvider, err := openaicompat.New(testCfg, nil)
		if err != nil {
			t.Fatal(err)
		}

		ctx := context.Background()
		resp, err := testProvider.Complete(ctx, []agent.Message{{Role: agent.RoleUser, Content: "test"}})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Content != "ok" {
			t.Errorf("Expected 'ok', got %q", resp.Content)
		}
		if attempts.Load() != 2 {
			t.Errorf("Expected 2 attempts, got %d", attempts.Load())
		}
		t.Logf("✅ Retries working: %d attempts", attempts.Load())
	})
}

// TestSubagents_RealProvider tests parallel subagents with real provider.
// This is the key test for PoC 3 + PoC 6 integration.
func TestSubagents_RealProvider(t *testing.T) {
	apiKey := os.Getenv("LLM_API_KEY")
	if apiKey == "" {
		t.Skip("LLM_API_KEY not set, skipping subagent integration test")
	}

	baseURL := os.Getenv("LLM_BASE_URL")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = "openrouter/free"
	}

	// --- Setup Tools ---
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(".")
	registry.Register(tools.NewReadFileTool(readFileConfig))

	writeFileConfig := tools.DefaultWriteFileConfig(".")
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	fetchConfig := tools.DefaultFetchConfig()
	registry.Register(tools.NewFetchTool(fetchConfig))

	toolExecutors := make(map[string]agent.ToolExecutor)
	providerTools := make([]openaicompat.ToolSpec, 0, len(registry.List()))
	for _, def := range registry.List() {
		toolExecutors[def.Name] = def.Executor
		params, _ := json.Marshal(def.Parameters)
		providerTools = append(providerTools, openaicompat.ToolSpec{
			Name:        def.Name,
			Description: def.Description,
			Parameters:  params,
		})
	}

	// --- Shared Provider (stateless, safe for concurrent use) ---
	cfg := openaicompat.Config{
		BaseURL:        baseURL,
		APIKey:         openaicompat.Secret(apiKey),
		Model:          model,
		MaxRetries:     2,
		Timeout:        120 * time.Second,
		RetryBaseDelay: 1 * time.Second,
	}
	sharedProvider, err := openaicompat.New(cfg, providerTools)
	if err != nil {
		t.Fatalf("Failed to create shared provider: %v", err)
	}

	// --- Subagent Runner Config ---
	runner := subagent.NewRunner(3) // max concurrency 3

	// --- Define Tasks ---
	tasks := []subagent.SubAgentConfig{
		{
			Name: "fetch-httpbin",
			Fn: func(ctx context.Context, input any) (any, error) {
				// Create agent for this task
				agentConfig := agent.AgentLoopConfig{
					Provider:      sharedProvider,
					MaxIterations: 5,
					Tools:         toolExecutors,
				}
				result, err := agent.AgentLoop(ctx, agentConfig, []agent.Message{
					{Role: agent.RoleUser, Content: "Haz fetch a https://httpbin.org/get y devuelve solo el campo 'origin' (tu IP)"},
				})
				if err != nil {
					return nil, err
				}
				// Extract last assistant message
				for i := len(result) - 1; i >= 0; i-- {
					if result[i].Role == agent.RoleAssistant && result[i].Content != "" {
						return result[i].Content, nil
					}
				}
				return "no response", nil
			},
		},
		{
			Name: "read-readme",
			Fn: func(ctx context.Context, input any) (any, error) {
				agentConfig := agent.AgentLoopConfig{
					Provider:      sharedProvider,
					MaxIterations: 5,
					Tools:         toolExecutors,
				}
				result, err := agent.AgentLoop(ctx, agentConfig, []agent.Message{
					{Role: agent.RoleUser, Content: "Lee el archivo README.md y devuelve las primeras 3 líneas"},
				})
				if err != nil {
					return nil, err
				}
				for i := len(result) - 1; i >= 0; i-- {
					if result[i].Role == agent.RoleAssistant && result[i].Content != "" {
						return result[i].Content, nil
					}
				}
				return "no response", nil
			},
		},
		{
			Name: "write-summary",
			Fn: func(ctx context.Context, input any) (any, error) {
				agentConfig := agent.AgentLoopConfig{
					Provider:      sharedProvider,
					MaxIterations: 5,
					Tools:         toolExecutors,
				}
				result, err := agent.AgentLoop(ctx, agentConfig, []agent.Message{
					{Role: agent.RoleUser, Content: `Escribe un archivo SUBAGENT_TEST.md con el contenido: "Test de subagentes paralelo completado - timestamp: ` + time.Now().Format(time.RFC3339) + `" y confirma que se escribió`},
				})
				if err != nil {
					return nil, err
				}
				for i := len(result) - 1; i >= 0; i-- {
					if result[i].Role == agent.RoleAssistant && result[i].Content != "" {
						return result[i].Content, nil
					}
				}
				return "no response", nil
			},
		},
	}

	// --- Run Subagents in Parallel ---
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	start := time.Now()
	results, err := runner.Run(ctx, tasks)
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Subagent runner failed: %v", err)
	}

	// --- Verify Results ---
	t.Logf("✅ Subagents completed in %v (3 tasks parallel, max concurrency 3)", elapsed)
	t.Logf("   Sequential would take ~3x longer")

	successCount := 0
	for _, r := range results {
		if r.Error != nil {
			t.Errorf("Task %s failed: %v", r.Name, r.Error)
		} else {
			successCount++
			t.Logf("   ✅ %s: %v", r.Name, r.Output)
		}
	}

	if successCount != 3 {
		t.Errorf("Expected 3 successful tasks, got %d", successCount)
	}

	// Verify parallel execution (should be ~1x not ~3x)
	// Each task takes ~30-60s, parallel should be ~60s, sequential ~180s
	if elapsed > 120*time.Second {
		t.Logf("⚠️  Warning: elapsed %v suggests possible sequential execution", elapsed)
	}
}

// TestHTTPServer_RealProvider tests the HTTP/SSE server (PoC 5) with real provider.
func TestHTTPServer_RealProvider(t *testing.T) {
	apiKey := os.Getenv("LLM_API_KEY")
	if apiKey == "" {
		t.Skip("LLM_API_KEY not set, skipping HTTP server integration test")
	}

	baseURL := os.Getenv("LLM_BASE_URL")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = "openrouter/free"
	}

	// --- Setup Tools ---
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(".")
	registry.Register(tools.NewReadFileTool(readFileConfig))

	writeFileConfig := tools.DefaultWriteFileConfig(".")
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	fetchConfig := tools.DefaultFetchConfig()
	registry.Register(tools.NewFetchTool(fetchConfig))

	toolExecutors := make(map[string]agent.ToolExecutor)
	providerTools := make([]openaicompat.ToolSpec, 0, len(registry.List()))
	for _, def := range registry.List() {
		toolExecutors[def.Name] = def.Executor
		params, _ := json.Marshal(def.Parameters)
		providerTools = append(providerTools, openaicompat.ToolSpec{
			Name:        def.Name,
			Description: def.Description,
			Parameters:  params,
		})
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// --- Real Provider ---
	cfg := openaicompat.Config{
		BaseURL:        baseURL,
		APIKey:         openaicompat.Secret(apiKey),
		Model:          model,
		MaxRetries:     2,
		Timeout:        60 * time.Second,
		RetryBaseDelay: 500 * time.Millisecond,
	}
	provider, err := openaicompat.New(cfg, providerTools)
	if err != nil {
		t.Fatalf("Failed to create provider: %v", err)
	}

	// --- HTTP Server Factory ---
	newAgent := func(onMessage func(agent.Message)) *httpapi.AgentRunner {
		return httpapi.NewAgentRunner(provider, toolExecutors, 8, logger)
	}

	api := httpapi.NewServer(httpapi.ServerConfig{
		NewAgent:       newAgent,
		Logger:         logger,
		MaxBody:        1 << 20,
		RequestTimeout: 2 * time.Minute,
	})

	ts := httptest.NewServer(api.Handler())
	defer ts.Close()

	// --- Test Health Endpoint ---
	t.Run("HealthEndpoint", func(t *testing.T) {
		resp, err := http.Get(ts.URL + "/health")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			t.Errorf("Health check failed: %d", resp.StatusCode)
		}
	})

	// --- Test Chat Endpoint with Streaming ---
	t.Run("ChatStreaming", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		reqBody := `{"messages":[{"role":"user","content":"Di 'Hola desde HTTP server' y nada más"}]}`
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/chat", strings.NewReader(reqBody))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode != http.StatusOK {
			t.Fatalf("Chat failed: %d", resp.StatusCode)
		}

		ct := resp.Header.Get("Content-Type")
		if !strings.HasPrefix(ct, "text/event-stream") {
			t.Fatalf("Expected SSE, got Content-Type: %s", ct)
		}

		// Parse SSE events
		eventCount := 0
		hasMessage := false
		hasDone := false

		// Simple SSE parsing
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			if err != nil {
				break
			}
			data := string(buf[:n])
			for _, line := range strings.Split(data, "\n") {
				if strings.HasPrefix(line, "event: ") {
					eventCount++
					event := strings.TrimPrefix(line, "event: ")
					if event == "message" {
						hasMessage = true
					}
					if event == "done" {
						hasDone = true
					}
				}
			}
			if hasDone {
				break
			}
		}

		if !hasMessage {
			t.Error("No message event received")
		}
		if !hasDone {
			t.Error("No done event received")
		}
		t.Logf("✅ HTTP/SSE server working: %d events, message:%v done:%v", eventCount, hasMessage, hasDone)
	})
}

// TestMCPIntegration_RealProvider tests MCP client (PoC 4) with real provider.
// This requires a running MCP server - skipped by default.
func TestMCPIntegration_RealProvider(t *testing.T) {
	t.Skip("Requires running MCP server - run manually with: go run ./cmd/mcp-demo")
}

// TestConcurrentLoad_RealProvider tests concurrent load with real provider (PoC 3 + 6).
func TestConcurrentLoad_RealProvider(t *testing.T) {
	if testing.Short() {
		t.Skip("Skipping load test in short mode")
	}

	apiKey := os.Getenv("LLM_API_KEY")
	if apiKey == "" {
		t.Skip("LLM_API_KEY not set")
	}

	baseURL := os.Getenv("LLM_BASE_URL")
	if baseURL == "" {
		baseURL = "https://openrouter.ai/api/v1"
	}
	model := os.Getenv("LLM_MODEL")
	if model == "" {
		model = "openrouter/free"
	}

	// --- Shared Provider ---
	cfg := openaicompat.Config{
		BaseURL:        baseURL,
		APIKey:         openaicompat.Secret(apiKey),
		Model:          model,
		MaxRetries:     1,
		Timeout:        60 * time.Second,
		RetryBaseDelay: 500 * time.Millisecond,
	}
	provider, err := openaicompat.New(cfg, nil)
	if err != nil {
		t.Fatal(err)
	}

	// --- Concurrent Requests ---
	const numRequests = 10
	var successCount atomic.Int32
	var errorCount atomic.Int32

	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	var wg sync.WaitGroup
	for i := 0; i < numRequests; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			_, err := provider.Complete(ctx, []agent.Message{
				{Role: agent.RoleUser, Content: fmt.Sprintf("Di 'OK %d' y nada más", id)},
			})
			if err != nil {
				errorCount.Add(1)
				t.Logf("Request %d failed: %v", id, err)
			} else {
				successCount.Add(1)
			}
		}(i)
	}

	wg.Wait()

	t.Logf("✅ Concurrent load test: %d/%d succeeded, %d errors", successCount.Load(), numRequests, errorCount.Load())

	if successCount.Load() < numRequests/2 {
		t.Errorf("Too many failures: %d/%d", successCount.Load(), numRequests)
	}
}