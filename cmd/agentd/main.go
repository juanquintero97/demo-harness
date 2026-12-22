// Package main runs the agent HTTP server with SSE streaming.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/joho/godotenv"
	"demo-harness/internal/agent"
	"demo-harness/internal/httpapi"
	"demo-harness/internal/provider/openaicompat"
	"demo-harness/internal/tools"
)

// findProjectRoot finds the project root directory by looking for go.mod
func findProjectRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "."
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentd:", err)
		os.Exit(1)
	}
}

func run() error {
	// Load .env file if present (from project root or current dir)
	projectRoot := findProjectRoot()
	_ = godotenv.Load(filepath.Join(projectRoot, ".env"))

	// Create workspace directory
	workspaceDir := filepath.Join(projectRoot, "workspace")
	if err := os.MkdirAll(workspaceDir, 0755); err != nil {
		return fmt.Errorf("failed to create workspace directory: %w", err)
	}

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	// Create tools
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(workspaceDir)
	registry.Register(tools.NewReadFileTool(readFileConfig))

	writeFileConfig := tools.DefaultWriteFileConfig(workspaceDir)
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	csvFileConfig := tools.DefaultCSVFileConfig(workspaceDir)
	registry.Register(tools.NewCSVFileTool(csvFileConfig))

	fetchConfig := tools.DefaultFetchConfig()
	// Restrict fetch to known public API domains for security (SSRF protection)
	fetchConfig.AllowedDomains = []string{"api-colombia.com", "httpbin.org", "jsonplaceholder.typicode.com", "openrouter.ai"}
	fetchConfig.BlockedDomains = []string{"localhost", "127.0.0.1", "0.0.0.0", "169.254.169.254"}
	registry.Register(tools.NewFetchTool(fetchConfig))

	// Convert to agent.ToolExecutor map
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

	// Build provider based on PROVIDER env var
	newAgent, err := buildAgentFactory(logger, toolExecutors, providerTools)
	if err != nil {
		return err
	}

	api := httpapi.NewServer(httpapi.ServerConfig{
		NewAgent:       newAgent,
		Logger:         logger,
		MaxBody:        1 << 20,
		RequestTimeout: 2 * time.Minute,
	})

	srv := &http.Server{
		Addr:              envOr("ADDR", "127.0.0.1:8080"),
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("listening", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		cancelBase()
		if cerr := srv.Close(); cerr != nil {
			logger.Error("close server", "error", cerr)
		}
		return fmt.Errorf("forced shutdown: %w", err)
	}
	return nil
}

// buildAgentFactory creates the agent factory based on PROVIDER env var.
func buildAgentFactory(logger *slog.Logger, toolExecutors map[string]agent.ToolExecutor, providerTools []openaicompat.ToolSpec) (httpapi.NewAgentFunc, error) {
	provider := os.Getenv("PROVIDER")
	switch provider {
	case "", "scripted":
		// Scripted mock provider for testing without API key
		mockProvider := agent.NewMockProvider([]agent.Message{
			{
				Role: agent.RoleAssistant,
				Content: "I'll use the echo tool to respond.",
				ToolCalls: []agent.ToolCall{
					{ID: "c1", Name: "echo", Arguments: json.RawMessage(`{"message":"hello from agentd"}`)},
				},
			},
			{
				Role:    agent.RoleAssistant,
				Content: "Done: the echo tool responded.",
			},
		})
		return func(onMessage func(agent.Message)) *httpapi.AgentRunner {
			return httpapi.NewAgentRunner(mockProvider, toolExecutors, 10, logger)
		}, nil

	case "openai":
		// Real OpenAI-compatible provider (OpenRouter, LiteLLM proxy, etc.)
		cfg := openaicompat.Config{
			BaseURL:        os.Getenv("LLM_BASE_URL"),
			APIKey:         openaicompat.Secret(os.Getenv("LLM_API_KEY")),
			Model:          os.Getenv("LLM_MODEL"),
			MaxRetries:     3,
			Timeout:        120 * time.Second,  // Aumentado a 120s para prompts multi-paso
			RetryBaseDelay: 500 * time.Millisecond,
		}
		p, err := openaicompat.New(cfg, providerTools)
		if err != nil {
			return nil, fmt.Errorf("configure provider: %w", err)
		}
		logger.Info("real provider configured", "config", cfg) // key is redacted via Secret
		return func(onMessage func(agent.Message)) *httpapi.AgentRunner {
			return httpapi.NewAgentRunner(p, toolExecutors, 8, logger)
		}, nil

	default:
		return nil, fmt.Errorf("unknown PROVIDER: %q (use 'scripted' or 'openai')", provider)
	}
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}