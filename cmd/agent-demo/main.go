// Package main demonstrates the agent loop with a mock provider.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"

	"demo-harness/internal/agent"
)

func main() {
	// Create a mock provider with a multi-turn conversation:
	// 1. User asks to echo a message
	// 2. Assistant calls echo tool
	// 3. Tool returns result
	// 4. Assistant gives final response
	toolCallID := "call_demo_1"
	toolCall := agent.ToolCall{
		ID:   toolCallID,
		Name: "echo",
		Arguments: json.RawMessage(`{"message":"Hola desde el harness!"}`),
	}

	responses := []agent.Message{
		{
			Role:      agent.RoleAssistant,
			Content:   "Voy a usar la herramienta echo para repetir tu mensaje.",
			ToolCalls: []agent.ToolCall{toolCall},
		},
		{
			Role:    agent.RoleAssistant,
			Content: "¡Listo! La herramienta echo devolvió: Echo: Hola desde el harness!",
		},
	}

	mock := agent.NewMockProvider(responses)

	echoTool := &agent.EchoToolExecutor{}
	config := agent.AgentLoopConfig{
		Provider:      mock,
		MaxIterations: 5,
		Tools: map[string]agent.ToolExecutor{
			"echo": echoTool,
		},
	}

	ctx := context.Background()
	initialMessages := []agent.Message{
		{Role: agent.RoleUser, Content: "Por favor, haz echo de 'Hola desde el harness!'"},
	}

	fmt.Println("=== Iniciando demostración del bucle del agente ===")
	fmt.Println()

	result, err := agent.AgentLoop(ctx, config, initialMessages)
	if err != nil {
		log.Fatalf("Error en el bucle del agente: %v", err)
	}

	fmt.Println("=== Conversación completa ===")
	for i, msg := range result {
		roleLabel := string(msg.Role)
		if msg.Role == agent.RoleTool {
			roleLabel = "tool (resultado)"
		}
		fmt.Printf("[%d] %s: %s\n", i+1, roleLabel, msg.Content)
		if len(msg.ToolCalls) > 0 {
			for _, tc := range msg.ToolCalls {
				fmt.Printf("    -> Tool call: %s(%s)\n", tc.Name, string(tc.Arguments))
			}
		}
		if msg.ToolCallID != "" {
			fmt.Printf("    (tool_call_id: %s)\n", msg.ToolCallID)
		}
	}

	fmt.Println()
	fmt.Printf("Llamadas al proveedor: %d\n", mock.CallCount())
	fmt.Println("=== Demostración completada ===")

	_ = os.Stdout.Sync()
}