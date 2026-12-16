// Package tools provides safe file system tools for the agent.
package tools

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"demo-harness/internal/agent"
)

// CSVFileConfig configures the csv_file tool.
type CSVFileConfig struct {
	BaseDir      string // Directory to confine reads/writes to
	MaxFileSize  int64  // Maximum bytes to read/write (0 = no limit)
	MaxRows      int    // Maximum rows to read (0 = no limit)
	AllowOverwrite bool  // Whether to allow overwriting existing files
	AllowSymlinks bool  // Whether to follow symlinks
}

// DefaultCSVFileConfig returns a safe default configuration.
func DefaultCSVFileConfig(baseDir string) CSVFileConfig {
	return CSVFileConfig{
		BaseDir:        baseDir,
		MaxFileSize:    10 * 1024 * 1024, // 10 MB default
		MaxRows:        10000,            // 10k rows default
		AllowOverwrite: true,
		AllowSymlinks:  false,
	}
}

// NewCSVFileTool creates a csv_file tool with the given configuration.
// Supports reading and writing CSV files.
func NewCSVFileTool(config CSVFileConfig) ToolDefinition {
	return ToolDefinition{
		Name:        "csv_file",
		Description: "Read or write CSV files within the allowed directory. Supports configurable delimiter, headers, and row limits.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"operation": map[string]any{
					"type":        "string",
					"description": "Operation to perform: 'read' or 'write'",
					"enum":        []string{"read", "write"},
				},
				"path": map[string]any{
					"type":        "string",
					"description": "Relative path to the CSV file",
				},
				"content": map[string]any{
					"type":        "string",
					"description": "Content to write (JSON array of objects or array of arrays). Required for write operation.",
				},
				"delimiter": map[string]any{
					"type":        "string",
					"description": "Field delimiter (default: ',')",
					"default":     ",",
				},
				"has_header": map[string]any{
					"type":        "boolean",
					"description": "Whether the CSV has a header row (default: true for read, required for write if content is array of objects)",
					"default":     true,
				},
				"max_rows": map[string]any{
					"type":        "integer",
					"description": "Maximum rows to read (0 = use config default, -1 = no limit)",
					"default":     0,
				},
			},
			"required": []string{"operation", "path"},
		},
		Executor: &csvFileExecutor{config: config},
	}
}

type csvFileExecutor struct {
	config CSVFileConfig
}

func (e *csvFileExecutor) Execute(ctx context.Context, call agent.ToolCall) (agent.ToolResult, error) {
	var args struct {
		Operation string `json:"operation"`
		Path      string `json:"path"`
		Content   string `json:"content"`
		Delimiter string `json:"delimiter"`
		HasHeader bool   `json:"has_header"`
		MaxRows   int    `json:"max_rows"`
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

	if args.Operation != "read" && args.Operation != "write" {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      "operation must be 'read' or 'write'",
		}, nil
	}

	if args.Operation == "write" && args.Content == "" {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      "content is required for write operation",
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

	// Set delimiter
	delimiter := ','
	if args.Delimiter != "" {
		if len(args.Delimiter) != 1 {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      "delimiter must be a single character",
			}, nil
		}
		delimiter = rune(args.Delimiter[0])
	}

	// Handle max rows
	maxRows := e.config.MaxRows
	if args.MaxRows != 0 {
		maxRows = args.MaxRows
	}

	switch args.Operation {
	case "read":
		return e.executeRead(call.ID, safePath, delimiter, args.HasHeader, maxRows)
	case "write":
		return e.executeWrite(call.ID, safePath, args.Content, delimiter, args.HasHeader)
	default:
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      "unknown operation",
		}, nil
	}
}

func (e *csvFileExecutor) executeRead(callID, safePath string, delimiter rune, hasHeader bool, maxRows int) (agent.ToolResult, error) {
	file, err := os.Open(safePath)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to open file: %v", err),
		}, nil
	}
	defer file.Close()

	// Check file size
	info, err := file.Stat()
	if err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to stat file: %v", err),
		}, nil
	}

	if e.config.MaxFileSize > 0 && info.Size() > e.config.MaxFileSize {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("file too large: %d bytes (max %d)", info.Size(), e.config.MaxFileSize),
		}, nil
	}

	// Read with size limit
	var reader io.Reader = file
	if e.config.MaxFileSize > 0 {
		reader = io.LimitReader(file, e.config.MaxFileSize)
	}

	csvReader := csv.NewReader(reader)
	csvReader.Comma = delimiter
	csvReader.FieldsPerRecord = -1 // Allow variable number of fields

	var records [][]string
	rowCount := 0
	for {
		record, err := csvReader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return agent.ToolResult{
				ToolCallID: callID,
				Error:      fmt.Sprintf("failed to parse CSV: %v", err),
			}, nil
		}
		records = append(records, record)
		rowCount++
		if maxRows > 0 && rowCount >= maxRows {
			break
		}
	}

	if len(records) == 0 {
		return agent.ToolResult{
			ToolCallID: callID,
			Content:    "[]",
		}, nil
	}

	// Convert to JSON
	var result any
	if hasHeader && len(records) > 1 {
		// Convert to array of objects using header row
		headers := records[0]
		data := records[1:]
		objArray := make([]map[string]string, 0, len(data))
		for _, row := range data {
			obj := make(map[string]string)
			for i, header := range headers {
				if i < len(row) {
					obj[header] = row[i]
				} else {
					obj[header] = ""
						}
			}
			objArray = append(objArray, obj)
		}
		result = objArray
	} else {
		// Return as array of arrays
		result = records
	}

	jsonBytes, err := json.Marshal(result)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to encode result: %v", err),
		}, nil
	}

	return agent.ToolResult{
		ToolCallID: callID,
		Content:    string(jsonBytes),
	}, nil
}

func (e *csvFileExecutor) executeWrite(callID string, safePath string, content string, delimiter rune, hasHeader bool) (agent.ToolResult, error) {
	// Parse content as JSON
	var data any
	if err := json.Unmarshal([]byte(content), &data); err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("content must be valid JSON: %v", err),
		}, nil
	}

	var records [][]string

	switch v := data.(type) {
	case []any:
		if len(v) == 0 {
			records = [][]string{}
		} else {
			// Check if first element is an object (map) or array
			first := v[0]
			if obj, ok := first.(map[string]any); ok {
				// Array of objects - need headers
				if !hasHeader {
					return agent.ToolResult{
						ToolCallID: callID,
						Error:      "has_header must be true when content is array of objects",
					}, nil
				}

				// Collect all unique keys as headers (preserving order from first object)
				headers := make([]string, 0, len(obj))
				for k := range obj {
					headers = append(headers, k)
				}
				// Sort headers for consistent output (optional, but nice)
				// For now, keep as-is from first object

				records = append(records, headers)

				for _, item := range v {
					if obj, ok := item.(map[string]any); ok {
						row := make([]string, len(headers))
						for i, h := range headers {
							if val, ok := obj[h]; ok {
								row[i] = fmt.Sprintf("%v", val)
							}
						}
						records = append(records, row)
					} else {
						return agent.ToolResult{
							ToolCallID: callID,
							Error:      "all elements must be objects when first element is object",
						}, nil
					}
				}
			} else if _, ok := first.([]any); ok {
				// Array of arrays
				for _, item := range v {
					if arr, ok := item.([]any); ok {
						row := make([]string, len(arr))
						for i, val := range arr {
							row[i] = fmt.Sprintf("%v", val)
						}
						records = append(records, row)
					} else {
						return agent.ToolResult{
							ToolCallID: callID,
							Error:      "all elements must be arrays when first element is array",
						}, nil
					}
				}
			} else {
				return agent.ToolResult{
					ToolCallID: callID,
					Error:      "content must be array of objects or array of arrays",
				}, nil
			}
		}
	default:
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      "content must be a JSON array",
		}, nil
	}

	// Check size limit
	// Estimate size by encoding to CSV first
	csvBuffer := &strings.Builder{}
	csvWriter := csv.NewWriter(csvBuffer)
	csvWriter.Comma = delimiter
	if err := csvWriter.WriteAll(records); err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to encode CSV: %v", err),
		}, nil
	}
	csvWriter.Flush()

	if e.config.MaxFileSize > 0 && int64(csvBuffer.Len()) > e.config.MaxFileSize {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("CSV content too large: %d bytes (max %d)", csvBuffer.Len(), e.config.MaxFileSize),
		}, nil
	}

	// Check if file exists and overwrite not allowed
	if !e.config.AllowOverwrite {
		if _, err := os.Stat(safePath); err == nil {
			return agent.ToolResult{
				ToolCallID: callID,
				Error:      fmt.Sprintf("file already exists: %s", safePath),
			}, nil
		}
	}

	// Create directory if needed
	dir := filepath.Dir(safePath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to create directory: %v", err),
		}, nil
	}

	// Write file
	file, err := os.Create(safePath)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to create file: %v", err),
		}, nil
	}
	defer file.Close()

	csvWriter = csv.NewWriter(file)
	csvWriter.Comma = delimiter
	if err := csvWriter.WriteAll(records); err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to write CSV: %v", err),
		}, nil
	}
	csvWriter.Flush()

	if err := csvWriter.Error(); err != nil {
		return agent.ToolResult{
			ToolCallID: callID,
			Error:      fmt.Sprintf("failed to flush CSV: %v", err),
		}, nil
	}

	return agent.ToolResult{
		ToolCallID: callID,
		Content:    fmt.Sprintf("CSV file written successfully: %s (%d rows, %d bytes)", safePath, len(records), csvBuffer.Len()),
	}, nil
}

func (e *csvFileExecutor) resolvePath(requestedPath string) (string, error) {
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

	// Verify extension is allowed (only .csv)
	ext := strings.ToLower(filepath.Ext(cleaned))
	if ext != ".csv" {
		return "", fmt.Errorf("file extension not allowed: %s (only .csv allowed)", ext)
	}

	// If symlinks not allowed, verify the resolved path is still within base
	if !e.config.AllowSymlinks {
		evalBase, err := filepath.EvalSymlinks(absBase)
		if err != nil {
			evalBase = absBase
		}

		evalTarget, err := filepath.EvalSymlinks(absTarget)
		if err != nil {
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