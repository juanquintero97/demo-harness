// Package tools provides safe file system tools for the agent.
package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"demo-harness/internal/agent"
)

// WriteFileConfig configures the write_file tool.
type WriteFileConfig struct {
	BaseDir      string // Directory to confine writes to
	MaxFileSize  int64  // Maximum bytes to write (0 = no limit)
	AllowOverwrite bool  // Whether to allow overwriting existing files
}

// DefaultWriteFileConfig returns a safe default configuration.
func DefaultWriteFileConfig(baseDir string) WriteFileConfig {
	return WriteFileConfig{
		BaseDir:       baseDir,
		MaxFileSize:   10 * 1024 * 1024, // 10 MB default
		AllowOverwrite: true,
	}
}

// NewWriteFileTool creates a write_file tool with the given configuration.
func NewWriteFileTool(config WriteFileConfig) ToolDefinition {
	return ToolDefinition{
		Name:        "write_file",
		Description: "Write content to a file within the allowed directory. Only supports plain text and markdown.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Relative path to the file to write",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Content to write (plain text or markdown)",
				},
			},
			"required": []string{"path", "content"},
		},
		Executor: &writeFileExecutor{config: config},
	}
}

type writeFileExecutor struct {
	config WriteFileConfig
}

func (e *writeFileExecutor) Execute(ctx context.Context, call agent.ToolCall) (agent.ToolResult, error) {
	var args struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := parseArguments(call.Arguments, &args); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid arguments: %v", err),
		}, nil
	}

	// Validate required fields
	if args.Path == "" {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      "path is required",
		}, nil
	}
	if args.Content == "" {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      "content is required",
		}, nil
	}

	// Validate and resolve the path
	safePath, err := e.resolvePath(args.Path)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      err.Error(),
		}, nil
	}

	// Check context cancellation
	select {
	case <-ctx.Done():
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      ctx.Err().Error(),
		}, nil
	default:
	}

	// Check file size limit
	contentBytes := []byte(args.Content)
	if e.config.MaxFileSize > 0 && int64(len(contentBytes)) > e.config.MaxFileSize {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("content too large: %d bytes (max %d)", len(contentBytes), e.config.MaxFileSize),
		}, nil
	}

	// Check if file exists and overwrite not allowed
	if !e.config.AllowOverwrite {
		if _, err := os.Stat(safePath); err == nil {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("file already exists: %s", args.Path),
			}, nil
		}
	}

	// Create directory if needed
	dir := filepath.Dir(safePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to create directory: %v", err),
		}, nil
	}

	// Write file
	if err := os.WriteFile(safePath, contentBytes, 0644); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to write file: %v", err),
		}, nil
	}

	return agent.ToolResult{
		ToolCallID: call.ID,
		Content:    fmt.Sprintf("File written successfully: %s (%d bytes)", args.Path, len(contentBytes)),
	}, nil
}

func (e *writeFileExecutor) resolvePath(requestedPath string) (string, error) {
	// Clean the requested path
	cleaned := filepath.Clean(requestedPath)

	// Reject absolute paths
	if filepath.IsAbs(cleaned) {
		return "", errors.New("absolute paths are not allowed")
	}

	// Reject paths that try to escape with ..
	if strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, string(filepath.Separator)+"..") {
		return "", errors.New("path traversal not allowed")
	}

	// Get absolute base directory
	absBase, err := filepath.Abs(e.config.BaseDir)
	if err != nil {
		return "", fmt.Errorf("invalid base directory: %w", err)
	}

	// Join and get absolute path of target
	targetPath := filepath.Join(absBase, cleaned)
	absTarget, err := filepath.Abs(targetPath)
	if err != nil {
		return "", fmt.Errorf("invalid target path: %w", err)
	}

	// Verify target is within base directory
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return "", fmt.Errorf("path resolution failed: %w", err)
	}

	if strings.HasPrefix(rel, "..") {
		return "", errors.New("path traversal not allowed")
	}

	// Verify extension is allowed (only .txt, .md, .markdown)
	ext := strings.ToLower(filepath.Ext(cleaned))
	allowedExts := map[string]bool{".txt": true, ".md": true, ".markdown": true}
	if ext != "" && !allowedExts[ext] {
		return "", fmt.Errorf("file extension not allowed: %s (allowed: .txt, .md, .markdown)", ext)
	}

	return absTarget, nil
}