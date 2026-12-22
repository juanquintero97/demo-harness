// Package tools provides safe file system tools for the agent.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"demo-harness/internal/agent"
)

// ToolDefinition describes a tool available to the agent.
type ToolDefinition struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON Schema
	Executor    agent.ToolExecutor
}

// ToolRegistry holds registered tools and allows lookup by name.
type ToolRegistry struct {
	tools map[string]ToolDefinition
}

func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]ToolDefinition),
	}
}

func (r *ToolRegistry) Register(def ToolDefinition) {
	r.tools[def.Name] = def
}

func (r *ToolRegistry) Get(name string) (ToolDefinition, bool) {
	def, ok := r.tools[name]
	return def, ok
}

func (r *ToolRegistry) List() []ToolDefinition {
	result := make([]ToolDefinition, 0, len(r.tools))
	for _, def := range r.tools {
		result = append(result, def)
	}
	return result
}

// DefaultDenyPatterns returns the default deny patterns for sensitive files.
func DefaultDenyPatterns() []string {
	return []string{
		".env",
		".env.*",
		"*.key",
		"*.pem",
		"id_rsa*",
		"*.secret",
		"*.token",
		"credentials*",
		"secrets*",
	}
}

// ReadFileConfig configures the read_file tool.
type ReadFileConfig struct {
	BaseDir      string   // Directory to confine reads to
	MaxFileSize  int64    // Maximum bytes to read (0 = no limit)
	AllowSymlinks bool    // Whether to follow symlinks
	DenyPatterns []string // Glob patterns for files to deny access to
}

// DefaultReadFileConfig returns a safe default configuration.
func DefaultReadFileConfig(baseDir string) ReadFileConfig {
	return ReadFileConfig{
		BaseDir:       baseDir,
		MaxFileSize:   10 * 1024 * 1024, // 10 MB default
		AllowSymlinks: false,
		DenyPatterns:  DefaultDenyPatterns(),
	}
}

// NewReadFileTool creates a read_file tool with the given configuration.
func NewReadFileTool(config ReadFileConfig) ToolDefinition {
	return ToolDefinition{
		Name:        "read_file",
		Description: "Read the contents of a file within the allowed directory",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Relative path to the file to read",
				},
			},
			"required": []string{"path"},
		},
		Executor: &readFileExecutor{config: config},
	}
}

type readFileExecutor struct {
	config ReadFileConfig
}

func (e *readFileExecutor) Execute(ctx context.Context, call agent.ToolCall) (agent.ToolResult, error) {
	var args struct {
		Path string `json:"path"`
	}
	if err := parseArguments(call.Arguments, &args); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid arguments: %v", err),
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

	// Open file with size limit; O_NONBLOCK prevents FIFO from blocking
	file, err := os.OpenFile(safePath, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to open file: %v", err),
		}, nil
	}
	defer func() { _ = file.Close() }()

	// Get file info for size check
	info, err := file.Stat()
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to stat file: %v", err),
		}, nil
	}

	if e.config.MaxFileSize > 0 && info.Size() > e.config.MaxFileSize {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("file too large: %d bytes (max %d)", info.Size(), e.config.MaxFileSize),
		}, nil
	}

	// Read with limit
	var reader io.Reader = file
	if e.config.MaxFileSize > 0 {
		reader = io.LimitReader(file, e.config.MaxFileSize)
	}

	content, err := io.ReadAll(reader)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to read file: %v", err),
		}, nil
	}

	return agent.ToolResult{
		ToolCallID: call.ID,
		Content:    string(content),
	}, nil
}

func (e *readFileExecutor) resolvePath(requestedPath string) (string, error) {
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

	// Check deny patterns on the cleaned path (before joining with base)
	if e.config.DenyPatterns != nil && matchesDenyPatterns(cleaned, e.config.DenyPatterns) {
		return "", errors.New("access denied: file matches deny pattern")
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

	// Check deny patterns on the final resolved path as well
	if e.config.DenyPatterns != nil && matchesDenyPatterns(absTarget, e.config.DenyPatterns) {
		return "", errors.New("access denied: file matches deny pattern")
	}

	// If symlinks not allowed, verify the resolved path is still within base
	if !e.config.AllowSymlinks {
		// First evaluate the base directory to handle case where base is a symlink (e.g., /var -> /private/var on macOS)
		evalBase, err := filepath.EvalSymlinks(absBase)
		if err != nil {
			evalBase = absBase
		}

		evalTarget, err := filepath.EvalSymlinks(absTarget)
		if err != nil {
			// If file doesn't exist, EvalSymlinks fails - that's OK, we'll catch it on open
			if !os.IsNotExist(err) {
				return "", fmt.Errorf("symlink resolution failed: %w", err)
			}
		} else {
			evalRel, err := filepath.Rel(evalBase, evalTarget)
			if err != nil || strings.HasPrefix(evalRel, "..") {
				return "", errors.New("symlink points outside allowed directory")
			}
			absTarget = evalTarget
		}
	}

	return absTarget, nil
}

func parseArguments(raw []byte, v any) error {
	return json.Unmarshal(raw, v)
}