// Package main demonstrates the agent loop with OpenRouter provider (using openaicompat).
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"demo-harness/internal/agent"
	"demo-harness/internal/provider/openaicompat"
	"demo-harness/internal/tools"
)

func main() {
	fmt.Println("=== Demostración con OpenRouter (Free Model Router) ===")
	fmt.Println()

	// Get project root directory (where go.mod is)
	projectRoot := findProjectRoot()

	// Load .env file if present
	_ = godotenv.Load(filepath.Join(projectRoot, ".env"))

	// Create workspace directory
	workspaceDir := filepath.Join(projectRoot, "workspace")
	if err := os.MkdirAll(workspaceDir, 0755); err != nil {
		log.Fatalf("Failed to create workspace directory: %v", err)
	}

	// Create tools first
	registry := tools.NewToolRegistry()
	readFileConfig := tools.DefaultReadFileConfig(workspaceDir)
	registry.Register(tools.NewReadFileTool(readFileConfig))

	// Write file tool (only .txt, .md, .markdown)
	writeFileConfig := tools.DefaultWriteFileConfig(workspaceDir)
	registry.Register(tools.NewWriteFileTool(writeFileConfig))

	// CSV file tool (only .csv)
	csvFileConfig := tools.DefaultCSVFileConfig(workspaceDir)
	registry.Register(tools.NewCSVFileTool(csvFileConfig))

	// Fetch tool for public APIs (restricted to known domains for security)
	fetchConfig := tools.DefaultFetchConfig()
	fetchConfig.AllowedDomains = []string{"api-colombia.com", "httpbin.org", "jsonplaceholder.typicode.com", "openrouter.ai"}
	fetchConfig.BlockedDomains = []string{"localhost", "127.0.0.1", "0.0.0.0", "169.254.169.254"}
	registry.Register(tools.NewFetchTool(fetchConfig))

	// Convert registry to agent.ToolExecutor map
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

	// Create OpenRouter provider with tools
	// LLM_* are the standard vars (shared with agentd); OPENROUTER_* are fallback for backwards compat
	baseURL := getEnvOrDefault("LLM_BASE_URL", getEnvOrDefault("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"))
	apiKey := getEnvOrDefault("LLM_API_KEY", os.Getenv("OPENROUTER_API_KEY"))
	model := getEnvOrDefault("LLM_MODEL", getEnvOrDefault("OPENROUTER_MODEL", "openrouter/free"))

	cfg := openaicompat.Config{
		BaseURL:        baseURL,
		APIKey:         openaicompat.Secret(apiKey),
		Model:          model,
		MaxRetries:     3,
		Timeout:        120 * time.Second,  // Aumentado a 120s para prompts multi-paso
		RetryBaseDelay: 500 * time.Millisecond,
	}
	openRouterProvider, err := openaicompat.New(cfg, providerTools)
	if err != nil {
		log.Fatalf("Failed to create OpenRouter provider: %v", err)
	}

	fmt.Printf("Modelo: %s\n", model)
	fmt.Printf("Base URL: %s\n", baseURL)
	fmt.Printf("Tools disponibles: %d\n\n", len(providerTools))

	// Configure agent loop
	agentConfig := agent.AgentLoopConfig{
		Provider:      openRouterProvider,
		MaxIterations: 10,
		Tools:         toolExecutors,
	}

	ctx := context.Background()

	// Interactive mode
	fmt.Println("--- Modo interactivo ---")
	fmt.Println("Escribe tu mensaje (o 'salir' para terminar):")
	fmt.Println()

	scanner := bufio.NewScanner(os.Stdin)
	var conversation []agent.Message

	for {
		fmt.Print("Usuario: ")
		if !scanner.Scan() {
			break
		}
		input := strings.TrimSpace(scanner.Text())
		if input == "salir" || input == "exit" || input == "quit" {
			break
		}
		if input == "" {
			continue
		}

		// Add user message to conversation
		conversation = append(conversation, agent.Message{
			Role:    agent.RoleUser,
			Content: input,
		})

		// Run agent loop with full conversation history
		result, err := agent.AgentLoop(ctx, agentConfig, conversation)
		if err != nil {
			log.Printf("Error en el bucle del agente: %v", err)
			continue
		}

		// Update conversation with new messages (only the new ones)
		newMessages := result[len(conversation):]
		conversation = result

		// Display new messages
		for _, msg := range newMessages {
			roleLabel := string(msg.Role)
			if msg.Role == agent.RoleTool {
				roleLabel = "tool (resultado)"
			}
			fmt.Printf("[%s] %s\n", roleLabel, msg.Content)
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
	}

	fmt.Println("=== Demostración completada ===")
}

func getEnvOrDefault(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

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