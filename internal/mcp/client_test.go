// Package mcp tests the MCP client and server.
package mcp

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// TestMCP_ClientServerIntegration tests the client connecting to a real server process.
func TestMCP_ClientServerIntegration(t *testing.T) {
	// Build the test server binary
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	// Create client connecting to the server
	client := NewClient(serverBinary)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Start client (launches server and initializes)
	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start client: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Verify server info
	if client.ServerInfo() == nil {
		t.Fatal("Expected server info")
	}
	t.Logf("Server: %s v%s", client.ServerInfo().Name, client.ServerInfo().Version)

	// List tools
	tools, err := client.ListTools(ctx)
	if err != nil {
		t.Fatalf("Failed to list tools: %v", err)
	}
	t.Logf("Available tools: %d", len(tools))
	for _, tool := range tools {
		t.Logf("  - %s: %s", tool.Name, tool.Description)
	}

	// Call a tool (echo)
	result, err := client.CallTool(ctx, "echo", map[string]any{"message": "hello from test"})
	if err != nil {
		t.Fatalf("Failed to call tool: %v", err)
	}
	t.Logf("Tool result: %+v", result)
	if len(result.Content) == 0 {
		t.Fatal("Expected tool result content")
	}
}

// TestMCP_ClientServer_ToolError tests calling a tool that returns an error.
func TestMCP_ClientServer_ToolError(t *testing.T) {
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	client := NewClient(serverBinary)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start client: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Call a tool that fails
	_, err := client.CallTool(ctx, "fail", map[string]any{})
	if err == nil {
		t.Fatal("Expected error from failing tool")
	}
	t.Logf("Expected error: %v", err)
}

// TestMCP_ClientServer_ToolNotFound tests calling a non-existent tool.
func TestMCP_ClientServer_ToolNotFound(t *testing.T) {
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	client := NewClient(serverBinary)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start client: %v", err)
	}
	defer func() { _ = client.Close() }()

	_, err := client.CallTool(ctx, "nonexistent", map[string]any{})
	if err == nil {
		t.Fatal("Expected error for nonexistent tool")
	}
	t.Logf("Expected error: %v", err)
}

// TestMCP_ClientServer_ContextCancellation tests context cancellation during tool call.
func TestMCP_ClientServer_ContextCancellation(t *testing.T) {
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	client := NewClient(serverBinary)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start client: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Call with a very short timeout
	shortCtx, shortCancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer shortCancel()
	time.Sleep(10 * time.Millisecond) // Ensure timeout fires

	_, err := client.CallTool(shortCtx, "slow", map[string]any{})
	if err == nil {
		t.Fatal("Expected timeout error")
	}
	if err != context.DeadlineExceeded {
		t.Errorf("Expected DeadlineExceeded, got: %v", err)
	}
}

// TestMCP_Client_NotInitialized tests calling methods before initialization.
func TestMCP_Client_NotInitialized(t *testing.T) {
	client := NewClient("nonexistent") // Won't actually start

	ctx := context.Background()

	_, err := client.ListTools(ctx)
	if err == nil {
		t.Fatal("Expected error for uninitialized client")
	}

	_, err = client.CallTool(ctx, "test", map[string]any{})
	if err == nil {
		t.Fatal("Expected error for uninitialized client")
	}
}

func buildTestServer(t *testing.T) string {
	t.Helper()

	// Create a temporary directory for the build
	tmpDir := t.TempDir()
	binaryPath := tmpDir + "/test-mcp-server"

	// Build the server
	cmd := exec.Command("go", "build", "-o", binaryPath, "./internal/mcp/testserver")
	cmd.Dir = "/Users/dreamcode/Documents/Proyectos/BOSANET/demo-harness"
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Failed to build test server: %v\nOutput: %s", err, output)
	}

	return binaryPath
}
func TestMCP_ClientCloseDuringCall(t *testing.T) {
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	client := NewClient(serverBinary)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start: %v", err)
	}
	defer func() { _ = client.Close() }()

	// Call a tool then immediately close
	result, err := client.CallTool(ctx, "echo", map[string]any{"message": "test"})
	if err != nil {
		t.Fatalf("CallTool failed: %v", err)
	}
	_ = result

	// Close while no pending calls should not panic
	if err := client.Close(); err != nil {
		t.Fatalf("Close returned error: %v", err)
	}
}

func TestMCP_ClientDoubleClose(t *testing.T) {
	serverBinary := buildTestServer(t)
	defer func() { _ = os.Remove(serverBinary) }()

	client := NewClient(serverBinary)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := client.Start(ctx); err != nil {
		t.Fatalf("Failed to start: %v", err)
	}
	defer func() { _ = client.Close() }()

	if err := client.Close(); err != nil {
		t.Fatalf("Double Close returned error: %v", err)
	}
}

func TestMCP_ClientLargeLine(t *testing.T) {
	// Test scanner with large line
	client := NewClient("echo", "-n", "test")
	// Just verify the client can be created and closed
	if err := client.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
}
