// Package mcp provides a simple MCP server for testing.
package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
)

// Server is a simple MCP server implementation for testing.
type Server struct {
	stdin  *bufio.Scanner
	stdout io.Writer
	stderr io.Writer

	tools map[string]ToolHandler
	mu    sync.RWMutex

	initialized bool
}

// ToolHandler handles a tool call.
type ToolHandler func(ctx context.Context, arguments map[string]any) (*ToolCallResult, error)

// NewServer creates a new MCP server using stdin/stdout.
func NewServer() *Server {
	return &Server{
		stdin:  bufio.NewScanner(os.Stdin),
		stdout: os.Stdout,
		stderr: os.Stderr,
		tools:  make(map[string]ToolHandler),
	}
}

// RegisterTool registers a tool handler.
func (s *Server) RegisterTool(name, description string, inputSchema map[string]any, handler ToolHandler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tools[name] = handler
}

// Run starts the server loop.
func (s *Server) Run(ctx context.Context) error {
	for s.stdin.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		line := s.stdin.Bytes()
		if len(line) == 0 {
			continue
		}

		var req JSONRPCRequest
		if err := json.Unmarshal(line, &req); err != nil {
			s.writeError(nil, -32700, "Parse error", err.Error())
			continue
		}

		s.handleRequest(ctx, req)
	}

	if err := s.stdin.Err(); err != nil {
		return fmt.Errorf("stdin error: %w", err)
	}

	return nil
}

func (s *Server) handleRequest(ctx context.Context, req JSONRPCRequest) {
	switch req.Method {
	case "initialize":
		s.handleInitialize(ctx, req)
	case "tools/list":
		s.handleToolsList(ctx, req)
	case "tools/call":
		s.handleToolCall(ctx, req)
	case "notifications/initialized":
		s.initialized = true
	default:
		s.writeError(&req.ID, -32601, "Method not found", req.Method)
	}
}

func (s *Server) handleInitialize(ctx context.Context, req JSONRPCRequest) {
	result := map[string]any{
		"protocolVersion": "2024-11-05",
		"serverInfo": map[string]any{
			"name":    "demo-mcp-server",
			"version": "0.1.0",
		},
		"capabilities": map[string]any{
			"tools": map[string]any{
				"listChanged": false,
			},
		},
	}
	s.writeResult(req.ID, result)
}

func (s *Server) handleToolsList(ctx context.Context, req JSONRPCRequest) {
	s.mu.RLock()
	tools := make([]Tool, 0, len(s.tools))
	for name := range s.tools {
		// We don't have description/schema stored, so use defaults
		tools = append(tools, Tool{
			Name:        name,
			Description: "Demo tool",
			InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
		})
	}
	s.mu.RUnlock()

	result := map[string]any{"tools": tools}
	s.writeResult(req.ID, result)
}

func (s *Server) handleToolCall(ctx context.Context, req JSONRPCRequest) {
	var params ToolCallRequest
	if req.Params != nil {
		data, _ := json.Marshal(req.Params)
		if err := json.Unmarshal(data, &params); err != nil {
			s.writeResponse(JSONRPCResponse{
				JSONRPC: "2.0",
				ID:      req.ID,
				Error:   &JSONRPCError{Code: -32700, Message: "parse params: " + err.Error()},
			})
			return
		}
	}

	s.mu.RLock()
	handler, ok := s.tools[params.Name]
	s.mu.RUnlock()

	if !ok {
		s.writeError(&req.ID, -32602, "Tool not found", params.Name)
		return
	}

	result, err := handler(ctx, params.Arguments)
	if err != nil {
		s.writeError(&req.ID, -32603, "Tool execution failed", err.Error())
		return
	}

	s.writeResult(req.ID, result)
}

func (s *Server) writeResult(id int64, result any) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		ID:      id,
	}
	data, _ := json.Marshal(result)
	resp.Result = data
	s.writeResponse(resp)
}

func (s *Server) writeError(id *int64, code int, message, data string) {
	resp := JSONRPCResponse{
		JSONRPC: "2.0",
		Error: &JSONRPCError{
			Code:    code,
			Message: message,
			Data:    data,
		},
	}
	if id != nil {
		resp.ID = *id
	}
	s.writeResponse(resp)
}

func (s *Server) writeResponse(resp JSONRPCResponse) {
	data, _ := json.Marshal(resp)
	_, _ = fmt.Fprintln(s.stdout, string(data))
}