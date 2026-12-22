// Package tools provides safe file system tools for the agent.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"demo-harness/internal/agent"
)

func TestCSVFile_ReadWrite(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Write CSV first
	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"[{\"name\":\"Juan\",\"age\":30,\"city\":\"Bogotá\"},{\"name\":\"María\",\"age\":25,\"city\":\"Medellín\"}]","has_header":true,"delimiter":","}`),
	}

	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("write error: %s", result.Error)
	}
	t.Logf("Write result: %s", result.Content)

	// Read CSV back
	readCall := agent.ToolCall{
		ID:        "r1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"test.csv","has_header":true,"delimiter":","}`),
	}

	result, err = tool.Executor.Execute(context.Background(), readCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("read error: %s", result.Error)
	}

	var data []map[string]string
	if err := json.Unmarshal([]byte(result.Content), &data); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if len(data) != 2 {
		t.Fatalf("expected 2 rows, got %d", len(data))
	}
	if data[0]["name"] != "Juan" || data[0]["age"] != "30" || data[0]["city"] != "Bogotá" {
		t.Fatalf("unexpected row 0: %+v", data[0])
	}
	if data[1]["name"] != "María" || data[1]["age"] != "25" || data[1]["city"] != "Medellín" {
		t.Fatalf("unexpected row 1: %+v", data[1])
	}
}

func TestCSVFile_ReadArrayOfArrays(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Write as array of arrays
	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test2.csv","content":"[[\"A\",\"B\",\"C\"],[\"1\",\"2\",\"3\"],[\"4\",\"5\",\"6\"]]","has_header":false,"delimiter":","}`),
	}

	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("write error: %s", result.Error)
	}

	// Read without header
	readCall := agent.ToolCall{
		ID:        "r1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"test2.csv","has_header":false,"delimiter":","}`),
	}

	result, err = tool.Executor.Execute(context.Background(), readCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("read error: %s", result.Error)
	}

	var data [][]string
	if err := json.Unmarshal([]byte(result.Content), &data); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	if len(data) != 3 {
		t.Fatalf("expected 3 rows, got %d", len(data))
	}
	if len(data[0]) != 3 || data[0][0] != "A" || data[0][1] != "B" || data[0][2] != "C" {
		t.Fatalf("unexpected header: %+v", data[0])
	}
}

func TestCSVFile_DelimiterSemicolon(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"[{\"col1\":\"a\",\"col2\":\"b\"}]","has_header":true,"delimiter":";"}`),
	}

	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("write error: %s", result.Error)
	}

	// Verify file content has semicolons
	content, err := os.ReadFile(filepath.Join(tmpDir, "test.csv"))
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if !strings.Contains(string(content), ";") {
		t.Fatalf("expected semicolon delimiter, got: %s", string(content))
	}
}

func TestCSVFile_MaxRows(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Write 100 rows
	var rows []map[string]string
	for i := 0; i < 100; i++ {
		rows = append(rows, map[string]string{"id": fmt.Sprintf("%d", i), "value": fmt.Sprintf("%d", i*2)})
	}
	content, _ := json.Marshal(rows)
	contentStr := string(content)
	// Escape for embedding in JSON
	escapedContent, _ := json.Marshal(contentStr)

	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"big.csv","content":` + string(escapedContent) + `,"has_header":true,"delimiter":","}`),
	}

	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("write error: %s", result.Error)
	}

	// Read with max_rows=5 (limits total rows including header)
	readCall := agent.ToolCall{
		ID:        "r1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"big.csv","has_header":true,"max_rows":5}`),
	}

	result, err = tool.Executor.Execute(context.Background(), readCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("read error: %s", result.Error)
	}

	var data []map[string]string
	if err := json.Unmarshal([]byte(result.Content), &data); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}

	// max_rows limits total rows (including header), so max_rows=5 gives header + 4 data rows
	if len(data) != 4 {
		t.Fatalf("expected 4 data rows (max_rows=5 includes header), got %d: %s", len(data), result.Content)
	}
	if data[0]["id"] != "0" || data[3]["id"] != "3" {
		t.Fatalf("unexpected rows: %+v", data)
	}
}

func TestCSVFile_PathTraversal(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	attempts := []string{
		"../etc/passwd.csv",
		"subdir/../../etc/passwd.csv",
		"/etc/passwd.csv",
		"..\\windows\\system32\\drivers\\etc\\hosts.csv",
	}

	for _, path := range attempts {
		call := agent.ToolCall{
			ID:        "t1",
			Name:      "csv_file",
			Arguments: json.RawMessage(`{"operation":"read","path":"` + path + `"}`),
		}
		result, err := tool.Executor.Execute(context.Background(), call)
		if err != nil {
			t.Fatalf("execute error for %s: %v", path, err)
		}
		if result.Error == "" {
			t.Errorf("path traversal not blocked for: %s", path)
		}
	}
}

func TestCSVFile_InvalidExtension(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	call := agent.ToolCall{
		ID:        "t1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.txt","content":"[]","has_header":true}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for .txt extension")
	}
}

func TestCSVFile_ReadNonexistent(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	call := agent.ToolCall{
		ID:        "t1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"nonexistent.csv"}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for nonexistent file")
	}
}

func TestCSVFile_EmptyFile(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Create empty file
	emptyPath := filepath.Join(tmpDir, "empty.csv")
	if err := os.WriteFile(emptyPath, []byte(""), 0644); err != nil {
		t.Fatalf("create file: %v", err)
	}

	call := agent.ToolCall{
		ID:        "t1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"empty.csv"}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("unexpected error: %s", result.Error)
	}
	if result.Content != "[]" {
		t.Fatalf("expected empty array, got: %s", result.Content)
	}
}

func TestCSVFile_OverwriteProtection(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	config.AllowOverwrite = false
	tool := NewCSVFileTool(config)

	// Write first time
	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"[{\"a\":1}]","has_header":true}`),
	}
	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("first write error: %s", result.Error)
	}

	// Try to overwrite
	writeCall2 := agent.ToolCall{
		ID:        "w2",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"[{\"b\":2}]","has_header":true}`),
	}
	result, err = tool.Executor.Execute(context.Background(), writeCall2)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error on overwrite when disabled")
	}
}

func TestCSVFile_MaxFileSize(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	config.MaxFileSize = 100 // Very small limit
	tool := NewCSVFileTool(config)

	// Try to write large content
	var rows []map[string]string
	for i := 0; i < 1000; i++ {
		rows = append(rows, map[string]string{"data": strings.Repeat("x", 100)})
	}
	content, _ := json.Marshal(rows)

	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"big.csv","content":` + string(content) + `,"has_header":true}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for file size limit")
	}
}

func TestCSVFile_ContextCancellation(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	call := agent.ToolCall{
		ID:        "t1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"any.csv"}`),
	}
	result, err := tool.Executor.Execute(ctx, call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for cancelled context")
	}
	if !strings.Contains(result.Error, "context canceled") {
		t.Errorf("expected context canceled error, got: %s", result.Error)
	}
}

func TestCSVFile_ReadFileWithHeaderOnly(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Write only header
	writeCall := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"header_only.csv","content":"[[\"name\",\"age\"]]","has_header":false,"delimiter":","}`),
	}

	result, err := tool.Executor.Execute(context.Background(), writeCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("write error: %s", result.Error)
	}

	// Read with has_header=true - returns array of arrays since there are no data rows
	readCall := agent.ToolCall{
		ID:        "r1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"header_only.csv","has_header":true}`),
	}

	result, err = tool.Executor.Execute(context.Background(), readCall)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error != "" {
		t.Fatalf("read error: %s", result.Error)
	}

	// Should return header row as array of arrays (no data rows to convert to objects)
	var data [][]string
	if err := json.Unmarshal([]byte(result.Content), &data); err != nil {
		t.Fatalf("unmarshal error: %v", err)
	}
	if len(data) != 1 || len(data[0]) != 2 || data[0][0] != "name" || data[0][1] != "age" {
		t.Fatalf("expected header row, got: %s", result.Content)
	}
}

func TestCSVFile_InvalidJSONContent(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"not valid json","has_header":true}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for invalid JSON")
	}
}

func TestCSVFile_MixedTypesInArray(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	// Mix of objects and arrays - should fail
	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"test.csv","content":"[{\"a\":1},[\"b\",2]]","has_header":true}`),
	}
	result, err := tool.Executor.Execute(context.Background(), call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for mixed types")
	}
}

func TestCSVFile_TimeoutContext(t *testing.T) {
	tmpDir := t.TempDir()
	config := DefaultCSVFileConfig(tmpDir)
	tool := NewCSVFileTool(config)

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Nanosecond)
	defer cancel()

	// Wait for context to expire
	time.Sleep(1 * time.Millisecond)

	call := agent.ToolCall{
		ID:        "t1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"read","path":"any.csv"}`),
	}
	result, err := tool.Executor.Execute(ctx, call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Error("expected error for timeout context")
	}
}
func TestCSVFile_SymlinkOutsideDenied(t *testing.T) {
	baseDir := t.TempDir()
	outsideDir := t.TempDir()

	// Create a symlink inside baseDir pointing outside
	linkPath := filepath.Join(baseDir, "link_to_outside")
	if err := os.Symlink(outsideDir, linkPath); err != nil {
		t.Fatal(err)
	}

	config := DefaultCSVFileConfig(baseDir)
	tool := NewCSVFileTool(config)

	ctx := context.Background()
	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"link_to_outside/x.csv","content":"[{\"a\":1}]","has_header":true}`),
	}

	result, err := tool.Executor.Execute(ctx, call)
	if err != nil {
		t.Fatalf("execute error: %v", err)
	}
	if result.Error == "" {
		t.Errorf("Expected symlink outside to be denied for csv_file, got: %s", result.Content)
	}
}

func TestCSVFile_DenyPatterns(t *testing.T) {
	baseDir := t.TempDir()
	config := DefaultCSVFileConfig(baseDir)
	tool := NewCSVFileTool(config)

	ctx := context.Background()

	// Test files that match deny patterns (without extra .csv extension since tool enforces .csv)
	// The deny patterns match against the full basename
	sensitivePaths := []string{
		".env",              // matches .env
		".env.production",   // matches .env.*
		"config.key",        // matches *.key
		"cert.pem",          // matches *.pem
		"id_rsa",            // matches id_rsa*
		"id_rsa.pub",        // matches id_rsa*
		"app.secret",        // matches *.secret
		"api.token",         // matches *.token
		"credentials",       // matches credentials*
		"secrets",           // matches secrets*
		"subdir/.env",       // matches .env in subdir
		"subdir/private.key", // matches *.key in subdir
	}

	for _, sensitivePath := range sensitivePaths {
		t.Run(sensitivePath, func(t *testing.T) {
			call := agent.ToolCall{
				ID:        "w1",
				Name:      "csv_file",
				Arguments: json.RawMessage(`{"operation":"write","path":"` + sensitivePath + `","content":"[{\"a\":1}]","has_header":true}`),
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

func TestCSVFile_DenyPatterns_CustomPatterns(t *testing.T) {
	baseDir := t.TempDir()
	config := DefaultCSVFileConfig(baseDir)
	config.DenyPatterns = []string{"*.secret.csv"}
	tool := NewCSVFileTool(config)

	ctx := context.Background()

	// Should be denied
	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"custom.secret.csv","content":"[{\"a\":1}]","has_header":true}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)
	if result.Error == "" {
		t.Errorf("Expected error for custom deny pattern, got none")
	}

	// Should be allowed
	call = agent.ToolCall{
		ID:        "w2",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"normal.csv","content":"[{\"a\":1}]","has_header":true}`),
	}
	result, _ = tool.Executor.Execute(ctx, call)
	if result.Error != "" {
		t.Errorf("Expected no error for allowed file, got: %s", result.Error)
	}
}

func TestCSVFile_DenyPatterns_Disabled(t *testing.T) {
	baseDir := t.TempDir()
	config := DefaultCSVFileConfig(baseDir)
	config.DenyPatterns = nil
	tool := NewCSVFileTool(config)

	ctx := context.Background()

	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"config.secret.csv","content":"[{\"a\":1}]","has_header":true}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Errorf("Expected no error with deny patterns disabled, got: %s", result.Error)
	}
}

func TestCSVFile_DenyPatterns_EmptyConfig(t *testing.T) {
	baseDir := t.TempDir()
	config := DefaultCSVFileConfig(baseDir)
	config.DenyPatterns = []string{}
	tool := NewCSVFileTool(config)

	ctx := context.Background()

	call := agent.ToolCall{
		ID:        "w1",
		Name:      "csv_file",
		Arguments: json.RawMessage(`{"operation":"write","path":"config.secret.csv","content":"[{\"a\":1}]","has_header":true}`),
	}
	result, _ := tool.Executor.Execute(ctx, call)

	if result.Error != "" {
		t.Errorf("Expected no error with empty deny patterns, got: %s", result.Error)
	}
}
