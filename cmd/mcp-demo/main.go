// Package main demonstrates the MCP client connecting to a server.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"demo-harness/internal/mcp"
)

func main() {
	fmt.Println("=== Demostración del cliente MCP ===")
	fmt.Println()

	// Build the test server
	fmt.Println("Compilando servidor MCP de prueba...")
	tmpDir, err := os.MkdirTemp("", "mcp-demo-*")
	if err != nil {
		log.Fatalf("Failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	serverBinary := filepath.Join(tmpDir, "test-mcp-server")
	cmd := exec.Command("go", "build", "-o", serverBinary, "./internal/mcp/testserver")
	cmd.Dir = "/Users/dreamcode/Documents/Proyectos/BOSANET/demo-harness"
	output, err := cmd.CombinedOutput()
	if err != nil {
		log.Fatalf("Failed to build test server: %v\n%s", err, output)
	}
	fmt.Printf("Servidor compilado en: %s\n\n", serverBinary)

	// Create client
	client := mcp.NewClient(serverBinary)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Start client (launches server and initializes)
	fmt.Println("Iniciando cliente MCP...")
	if err := client.Start(ctx); err != nil {
		log.Fatalf("Failed to start client: %v", err)
	}
	defer func() { _ = client.Close() }()

	fmt.Printf("Conectado a: %s v%s\n\n", client.ServerInfo().Name, client.ServerInfo().Version)

	// List tools
	fmt.Println("--- Listando tools disponibles ---")
	tools, err := client.ListTools(ctx)
	if err != nil {
		log.Fatalf("Failed to list tools: %v", err)
	}
	for _, tool := range tools {
		fmt.Printf("  • %s: %s\n", tool.Name, tool.Description)
	}
	fmt.Println()

	// Call echo tool
	fmt.Println("--- Llamando a la tool 'echo' ---")
	result, err := client.CallTool(ctx, "echo", map[string]any{"message": "¡Hola desde el cliente MCP!"})
	if err != nil {
		log.Fatalf("Failed to call echo tool: %v", err)
	}
	for _, content := range result.Content {
		fmt.Printf("  Resultado: %s\n", content.Text)
	}
	fmt.Println()

	// Call fail tool (expected to error)
	fmt.Println("--- Llamando a la tool 'fail' (esperamos error) ---")
	_, err = client.CallTool(ctx, "fail", map[string]any{})
	if err != nil {
		fmt.Printf("  Error esperado: %v\n", err)
	} else {
		fmt.Println("  ERROR: Se esperaba un fallo pero la tool tuvo éxito")
	}
	fmt.Println()

	fmt.Println("=== Demostración completada ===")
}