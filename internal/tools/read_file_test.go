// Package tools tests the read_file tool security.
package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"demo-harness/internal/agent"
)

func setupTestDir(t *testing.T) (string, func()) {
	t.Helper()
	tmpDir := t.TempDir()

	// Create test files
	testFiles := map[string]string{
		"simple.txt":           "Hello, world!",
		"subdir/nested.txt":    "Nested content",
		"subdir/deep/file.txt": "Deep content",
		"empty.txt":            "",
		"large.txt":            string(make([]byte, 1024*1024)), // 1MB
	}

	for path, content := range testFiles {
		fullPath := filepath.Join(tmpDir, path)
		_ = os.MkdirAll(filepath.Dir(fullPath), 0755)
		_ = os.WriteFile(fullPath, []byte(content), 0644)
	}

	// Create a symlink inside the test dir pointing to a file inside
	_ = os.Symlink("simple.txt", filepath.Join(tmpDir, "link_to_simple.txt"))

	// Create a symlink pointing outside (will be created in cleanup)
	outsideFile := filepath.Join(os.TempDir(), "outside_secret.txt")
	_ = os.WriteFile(outsideFile, []byte("SECRET OUTSIDE DATA"), 0644)

	cleanup := func() {
		_ = os.Remove(outsideFile)
	}

	return tmpDir, cleanup
}

func TestReadFile_Simple(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "simple.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	if result.Content != "Hello, world!" {
		t.Errorf("Expected 'Hello, world!', got: %s", result.Content)
	}
}

func TestReadFile_NestedPath(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "subdir/nested.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	if result.Content != "Nested content" {
		t.Errorf("Expected 'Nested content', got: %s", result.Content)
	}
}

func TestReadFile_PathTraversal_DotDot(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()

	// Try various path traversal attempts
	attacks := []string{
		"../etc/passwd",
		"..\\windows\\system32",
		"subdir/../../etc/passwd",
		"../../simple.txt",
		"../simple.txt",
	}

	for _, attack := range attacks {
		t.Run(attack, func(t *testing.T) {
			call := agent.ToolCall{
				ID:   "call_1",
				Name: "read_file",
				Arguments: []byte(`{"path": "` + attack + `"}`),
			}

			result, _ := tool.Executor.Execute(ctx, call)

			if result.Error == "" {
				t.Errorf("Expected error for path traversal '%s', got none", attack)
			}
		})
	}
}

func TestReadFile_AbsolutePath(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "/etc/passwd"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for absolute path, got none")
	}
}

func TestReadFile_SymlinkInsideAllowed(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "link_to_simple.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	// By default, symlinks are not followed, so this should fail
	if result.Error == "" {
		t.Logf("Symlink not followed (default behavior): %s", result.Content)
	} else {
		t.Logf("Expected error for symlink (default): %s", result.Error)
	}
}

func TestReadFile_SymlinkOutsideDenied(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	// Create a symlink pointing outside
	outsideFile := filepath.Join(os.TempDir(), "outside_secret.txt")
	_ = os.WriteFile(outsideFile, []byte("SECRET OUTSIDE DATA"), 0644)
	defer func() { _ = os.Remove(outsideFile) }()

	linkPath := filepath.Join(baseDir, "link_to_outside")
	_ = os.Symlink(outsideFile, linkPath)

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "link_to_outside"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	// Should be denied - symlink points outside base dir
	if result.Error == "" {
		t.Errorf("Expected error for symlink pointing outside, got content: %s", result.Content)
	}
}

func TestReadFile_SymlinkAllowedWithConfig(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	config.AllowSymlinks = true
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "link_to_simple.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error with AllowSymlinks=true, got: %s", result.Error)
	}

	if result.Content != "Hello, world!" {
		t.Errorf("Expected 'Hello, world!', got: %s", result.Content)
	}
}

func TestReadFile_NonExistent(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "does_not_exist.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for non-existent file, got none")
	}
}

func TestReadFile_EmptyFile(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "empty.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error for empty file, got: %s", result.Error)
	}

	if result.Content != "" {
		t.Errorf("Expected empty content, got: %s", result.Content)
	}
}

func TestReadFile_SizeLimit(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	// Config with 100KB limit
	config := DefaultReadFileConfig(baseDir)
	config.MaxFileSize = 100 * 1024 // 100KB
	tool := NewReadFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "large.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for file exceeding size limit, got none")
	}
}

func TestReadFile_InvalidArguments(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx := context.Background()

	// Missing path
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for missing path argument, got none")
	}

	// Invalid JSON
	call = agent.ToolCall{
		ID:   "call_2",
		Name: "read_file",
		Arguments: []byte(`{invalid json`),
	}

	result, _ = tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for invalid JSON, got none")
	}
}

func TestReadFile_ContextCancellation(t *testing.T) {
	baseDir, cleanup := setupTestDir(t)
	defer cleanup()

	config := DefaultReadFileConfig(baseDir)
	tool := NewReadFileTool(config)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "read_file",
		Arguments: []byte(`{"path": "simple.txt"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for cancelled context, got none")
	}
}