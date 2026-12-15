// Package main demonstrates the SSE server with agent streaming.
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
	"demo-harness/internal/server"
)

func main() {
	fmt.Println("=== Demostración del servidor SSE con agente ===")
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

	responses := []agent.Message{
		{
			Role:      agent.RoleAssistant,
			Content:   "Voy a usar la herramienta echo para repetir tu mensaje vía streaming.",
			ToolCalls: []agent.ToolCall{toolCall},
		},
		{
			Role:    agent.RoleAssistant,
			Content: "¡Listo! La herramienta echo devolvió: Result from echo: Hola desde SSE!",
		},
	}

	mockProvider := server.NewStreamingMockProvider(responses, 200*time.Millisecond, false)

	// Create tools
	echoTool := server.NewMockToolExecutor("echo", 100*time.Millisecond, false)

	// Create agent service
	agentSvc := server.NewAgentService(mockProvider, map[string]agent.ToolExecutor{"echo": echoTool}, 10, logger)

	// Create SSE server
	sseServer := server.NewSSEServer(":8080", agentSvc, logger)

	// Start server with graceful shutdown
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	go func() {
		fmt.Println("Servidor iniciado en http://localhost:8080")
		fmt.Println("Endpoints:")
		fmt.Println("  GET  /health  - Health check")
		fmt.Println("  POST /chat    - Chat con SSE streaming")
		fmt.Println()
		fmt.Println("Prueba con curl:")
		fmt.Println("  curl -N -X POST http://localhost:8080/chat \\")
		fmt.Println("    -H 'Content-Type: application/json' \\")
		fmt.Println("    -d '{\"messages\":[{\"role\":\"user\",\"content\":\"Hola\"}]}'")
		fmt.Println()

		if err := sseServer.StartWithContext(ctx); err != nil && err != http.ErrServerClosed {
			logger.Error("server error", "error", err)
		}
	}()

	// Wait for shutdown signal
	<-ctx.Done()
	fmt.Println("\nApagando servidor...")

	// Give some time for graceful shutdown
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer shutdownCancel()

	<-shutdownCtx.Done()
	fmt.Println("Servidor detenido")
}