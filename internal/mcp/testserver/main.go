// Package main is a test MCP server for integration tests.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"demo-harness/internal/mcp"
)

func main() {
	server := mcp.NewServer()

	// Register echo tool
	server.RegisterTool("echo", "Echoes back the message", map[string]any{
		"type": "object",
		"properties": map[string]any{
			"message": map[string]any{"type": "string"},
		},
		"required": []string{"message"},
	}, func(ctx context.Context, args map[string]any) (*mcp.ToolCallResult, error) {
		msg, _ := args["message"].(string)
		return &mcp.ToolCallResult{
			Content: []mcp.ToolContent{{Type: "text", Text: fmt.Sprintf("Echo: %s", msg)}},
		}, nil
	})

	// Register fail tool
	server.RegisterTool("fail", "Always fails", map[string]any{
		"type": "object",
		"properties": map[string]any{},
	}, func(ctx context.Context, args map[string]any) (*mcp.ToolCallResult, error) {
		return nil, fmt.Errorf("intentional failure")
	})

	// Register slow tool
	server.RegisterTool("slow", "Slow tool for timeout testing", map[string]any{
		"type": "object",
		"properties": map[string]any{},
	}, func(ctx context.Context, args map[string]any) (*mcp.ToolCallResult, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(5 * time.Second):
			return &mcp.ToolCallResult{
				Content: []mcp.ToolContent{{Type: "text", Text: "slow done"}},
			}, nil
		}
	})

	ctx := context.Background()
	if err := server.Run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Server error: %v\n", err)
		os.Exit(1)
	}
}