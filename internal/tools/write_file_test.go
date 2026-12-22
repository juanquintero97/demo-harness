// Package tools tests the write_file tool.
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"demo-harness/internal/agent"
)

func setupWriteTestDir(t *testing.T) (string, func()) {
	t.Helper()
	tmpDir := t.TempDir()
	return tmpDir, func() {}
}

func TestWriteFile_Simple(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "test.txt", "content": "Hello, world!"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	// Verify file was written
	content, err := os.ReadFile(filepath.Join(baseDir, "test.txt"))
	if err != nil {
		t.Fatalf("Failed to read written file: %v", err)
	}
	if string(content) != "Hello, world!" {
		t.Errorf("Expected 'Hello, world!', got: %s", string(content))
	}
}

func TestWriteFile_Markdown(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "notes.md", "content": "# Title\n\nContent here"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	content, err := os.ReadFile(filepath.Join(baseDir, "notes.md"))
	if err != nil {
		t.Fatalf("Failed to read written file: %v", err)
	}
	if string(content) != "# Title\n\nContent here" {
		t.Errorf("Content mismatch")
	}
}

func TestWriteFile_NestedDirectory(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "subdir/deep/file.md", "content": "Deep content"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error, got: %s", result.Error)
	}

	content, err := os.ReadFile(filepath.Join(baseDir, "subdir", "deep", "file.md"))
	if err != nil {
		t.Fatalf("Failed to read written file: %v", err)
	}
	if string(content) != "Deep content" {
		t.Errorf("Content mismatch")
	}
}

func TestWriteFile_PathTraversal_DotDot(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()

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
				Name: "write_file",
				Arguments: []byte(`{"path": "` + attack + `", "content": "evil"}`),
			}

			result, _ := tool.Executor.Execute(ctx, call)

			if result.Error == "" {
				t.Errorf("Expected error for path traversal '%s', got none", attack)
			}
		})
	}
}

func TestWriteFile_AbsolutePath(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "/etc/passwd", "content": "evil"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for absolute path, got none")
	}
}

func TestWriteFile_InvalidExtension(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	invalidExts := []string{
		"test.exe",
		"test.sh",
		"test.py",
		"test.js",
		"test.html",
		"test.json",
		"test.bin",
	}

	for _, ext := range invalidExts {
		t.Run(ext, func(t *testing.T) {
			call := agent.ToolCall{
				ID:   "call_1",
				Name: "write_file",
				Arguments: []byte(`{"path": "` + ext + `", "content": "test"}`),
			}

			result, _ := tool.Executor.Execute(ctx, call)

			if result.Error == "" {
				t.Errorf("Expected error for invalid extension '%s', got none", ext)
			}
		})
	}
}

func TestWriteFile_ValidExtensions(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	validExts := []string{
		"test.txt",
		"test.md",
		"test.markdown",
		"test.MD",
		"test.TXT",
		"subdir/test.md",
	}

	for _, ext := range validExts {
		t.Run(ext, func(t *testing.T) {
			call := agent.ToolCall{
				ID:   "call_1",
				Name: "write_file",
				Arguments: []byte(`{"path": "` + ext + `", "content": "test"}`),
			}

			result, _ := tool.Executor.Execute(ctx, call)

			if result.Error != "" {
				t.Errorf("Expected no error for valid extension '%s', got: %s", ext, result.Error)
			}
		})
	}
}

func TestWriteFile_NoOverwrite(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	// Pre-create file
	_ = os.WriteFile(filepath.Join(baseDir, "existing.txt"), []byte("original"), 0644)

	config := DefaultWriteFileConfig(baseDir)
	config.AllowOverwrite = false
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "existing.txt", "content": "new content"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for overwrite not allowed, got none")
	}
}

func TestWriteFile_WithOverwrite(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	// Pre-create file
	_ = os.WriteFile(filepath.Join(baseDir, "existing.txt"), []byte("original"), 0644)

	config := DefaultWriteFileConfig(baseDir)
	config.AllowOverwrite = true
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "existing.txt", "content": "new content"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Fatalf("Expected no error with overwrite allowed, got: %s", result.Error)
	}

	content, _ := os.ReadFile(filepath.Join(baseDir, "existing.txt"))
	if string(content) != "new content" {
		t.Errorf("File not overwritten")
	}
}

func TestWriteFile_SizeLimit(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	config.MaxFileSize = 100 // 100 bytes
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	largeContent := string(make([]byte, 200)) // 200 bytes
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "large.txt", "content": "` + largeContent + `"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for content exceeding size limit, got none")
	}
}

func TestWriteFile_InvalidArguments(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	// Missing path
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"content": "test"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for missing path, got none")
	}

	// Missing content
	call = agent.ToolCall{
		ID:   "call_2",
		Name: "write_file",
		Arguments: []byte(`{"path": "test.txt"}`),
	}

	result, _ = tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for missing content, got none")
	}

	// Invalid JSON
	call = agent.ToolCall{
		ID:   "call_3",
		Name: "write_file",
		Arguments: []byte(`{invalid json`),
	}

	result, _ = tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for invalid JSON, got none")
	}
}

func TestWriteFile_ContextCancellation(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "test.txt", "content": "test"}`),
	}

	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error == "" {
		t.Fatal("Expected error for cancelled context, got none")
	}
}
func TestWriteFile_SymlinkOutsideDenied(t *testing.T) {
	baseDir := t.TempDir()
	outsideDir := t.TempDir()

	// Create a symlink inside baseDir pointing outside
	linkPath := filepath.Join(baseDir, "link_to_outside")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		t.Fatal(err)
	}

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:        "w1",
		Name:      "write_file",
		Arguments: json.RawMessage(`{"path":"link_to_outside/x.txt","content":"secret"}`),
	}

	result, err := tool.Executor.Execute(ctx, call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Errorf("Expected symlink outside to be denied, got: %s", result.Content)
	}
}

func TestWriteFile_DenyPatterns(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	sensitivePaths := []string{
		".env",
		".env.production",
		"config.key",
		"cert.pem",
		"id_rsa",
		"id_rsa.pub",
		"app.secret",
		"api.token",
		"credentials.json",
		"secrets.yml",
		"subdir/.env",
		"subdir/private.key",
	}

	for _, sensitivePath := range sensitivePaths {
		t.Run(sensitivePath, func(t *testing.T) {
			call := agent.ToolCall{
				ID:   "call_1",
				Name: "write_file",
				Arguments: []byte(`{"path": "` + sensitivePath + `", "content": "test"}`),
			}

			result, _ := tool.Executor.Execute(ctx, call)

			if result.Error == "" {
				t.Errorf("Expected error for denied file '%s', got none", sensitivePath)
			}
			if !strings.Contains(result.Error, "deny pattern") {
				t.Errorf("Expected 'deny pattern' error for '%s', got: %s", sensitivePath, result.Error)
			}
		})
	}
}

func TestWriteFile_DenyPatterns_CustomPatterns(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	// Override with custom deny patterns
	config.DenyPatterns = []string{"*.secret"}
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	// Should be denied
	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "custom.secret", "content": "test"}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)
	if result.Error == "" {
		t.Errorf("Expected error for custom deny pattern, got none")
	}

	// Should be allowed
	call = agent.ToolCall{
		ID:   "call_2",
		Name: "write_file",
		Arguments: []byte(`{"path": "normal.txt", "content": "test"}`),
	}
	result, _ = tool.Executor.Execute(ctx, call)
	if result.Error != "" {
		t.Errorf("Expected no error for allowed file, got: %s", result.Error)
	}
}

func TestWriteFile_DenyPatterns_Disabled(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	// Disable deny patterns
	config.DenyPatterns = nil
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "config.secret.txt", "content": "SECRET=123"}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Errorf("Expected no error with deny patterns disabled, got: %s", result.Error)
	}
}

func TestWriteFile_DenyPatterns_EmptyConfig(t *testing.T) {
	baseDir, cleanup := setupWriteTestDir(t)
	defer cleanup()

	config := DefaultWriteFileConfig(baseDir)
	config.DenyPatterns = []string{} // Empty slice
	tool := NewWriteFileTool(config)

	ctx := context.Background()

	call := agent.ToolCall{
		ID:   "call_1",
		Name: "write_file",
		Arguments: []byte(`{"path": "config.secret.txt", "content": "SECRET=123"}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Errorf("Expected no error with empty deny patterns, got: %s", result.Error)
	}
}
