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
	"syscall"
	"time"

	"demo-harness/internal/agent"
	"demo-harness/internal/httpapi"
	"demo-harness/internal/tools"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentd:", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	// Create tools
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(".")
	registry.Register(tools.NewReadFileTool(readFileConfig))

	writeFileConfig := tools.DefaultWriteFileConfig(".")
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	fetchConfig := tools.DefaultFetchConfig()
	registry.Register(tools.NewFetchTool(fetchConfig))

	// Convert to agent.ToolExecutor map
	toolExecutors := make(map[string]agent.ToolExecutor)
	for _, def := range registry.List() {
		toolExecutors[def.Name] = def.Executor
	}

	// Create provider (mock for demo, can be swapped for real provider)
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

	// Factory function for creating agent per request
	newAgent := func(onMessage func(agent.Message)) *httpapi.AgentRunner {
		return httpapi.NewAgentRunner(mockProvider, toolExecutors, 10, logger)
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

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}