// Package main demonstrates the SSE server with agent streaming using httpapi.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"time"

	"demo-harness/internal/agent"
	"demo-harness/internal/httpapi"
)

func main() {
	fmt.Println("=== Demostración del servidor SSE con agente (httpapi) ===")
	fmt.Println()

	// Create logger
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelDebug}))

	// Create mock provider with a multi-turn conversation
	toolCallID := "call_demo_1"
	toolCall := agent.ToolCall{
		ID:   toolCallID,
		Name: "echo",
		Arguments: []byte(`{"message":"Hola desde SSE!"}`),
	}

	var callCount int
	mockProvider := httpapi.NewProviderFunc(func(ctx context.Context, history []agent.Message) (agent.Message, error) {
		callCount++
		if callCount == 1 {
			return agent.Message{
				Role:      agent.RoleAssistant,
				Content:   "Voy a usar la herramienta echo para repetir tu mensaje vía streaming.",
				ToolCalls: []agent.ToolCall{toolCall},
			}, nil
		}
		return agent.Message{
			Role:    agent.RoleAssistant,
			Content: "¡Listo! La herramienta echo devolvió: Result from echo: Hola desde SSE!",
		}, nil
	})

	// Create tools
	echoTool := httpapi.NewMockToolExecutor("echo", 100*time.Millisecond, false)

	// Create agent runner factory
	newAgent := func(onMessage func(agent.Message)) *httpapi.AgentRunner {
		return httpapi.NewAgentRunner(mockProvider, map[string]agent.ToolExecutor{"echo": echoTool}, 10, logger)
	}

	// Create httpapi server
	api := httpapi.NewServer(httpapi.ServerConfig{
		NewAgent:       newAgent,
		Logger:         logger,
		MaxBody:        1 << 20,
		RequestTimeout: 2 * time.Minute,
	})

	// Start server with graceful shutdown
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	server := &http.Server{
		Addr:              ":8080",
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		fmt.Println("Servidor iniciado en http://localhost:8080")
		fmt.Println("Endpoints:")
		fmt.Println("  GET  /health  - Health check")
		fmt.Println("  POST /v1/chat - Chat con SSE streaming")
		fmt.Println()
		fmt.Println("Prueba con curl:")
		fmt.Println("  curl -N -X POST http://localhost:8080/v1/chat \\")
		fmt.Println("    -H 'Content-Type: application/json' \\")
		fmt.Println("    -H 'Accept: text/event-stream' \\")
		fmt.Println("    -d '{\"messages\":[{\"role\":\"user\",\"content\":\"Hola\"}]}'")
		fmt.Println()

		if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", "error", err)
		}
	}()

	// Wait for shutdown signal
	<-ctx.Done()
	fmt.Println("\nApagando servidor...")

	// Give some time for graceful shutdown
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown error", "error", err)
	}
	fmt.Println("Servidor detenido")
}

// ProviderFunc allows using a function as a provider
type ProviderFunc func(ctx context.Context, history []agent.Message) (agent.Message, error)

func (f ProviderFunc) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	return f(ctx, history)
}

func NewProviderFunc(f func(ctx context.Context, history []agent.Message) (agent.Message, error)) ProviderFunc {
	return ProviderFunc(f)
}