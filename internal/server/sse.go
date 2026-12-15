// Package server provides an HTTP server with SSE streaming for the agent.
package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"time"

	"demo-harness/internal/agent"
)

// SSEServer is an HTTP server that exposes the agent loop via SSE.
type SSEServer struct {
	server   *http.Server
	agent    *AgentService
	logger   *slog.Logger
	mu       sync.Mutex
	clients  map[chan []byte]bool
}

// AgentService wraps the agent loop for HTTP handling.
type AgentService struct {
	provider agent.Provider
	tools    map[string]agent.ToolExecutor
	maxIter  int
	logger   *slog.Logger
}

// NewAgentService creates a new agent service.
func NewAgentService(provider agent.Provider, tools map[string]agent.ToolExecutor, maxIter int, logger *slog.Logger) *AgentService {
	if maxIter <= 0 {
		maxIter = 10
	}
	return &AgentService{
		provider: provider,
		tools:    tools,
		maxIter:  maxIter,
		logger:   logger,
	}
}

// RunAgent executes the agent loop and sends events to the provided channel.
func (s *AgentService) RunAgent(ctx context.Context, initialMessages []agent.Message, eventCh chan<- SSEEvent) error {
	messages := make([]agent.Message, len(initialMessages))
	copy(messages, initialMessages)

	for i := 0; i < s.maxIter; i++ {
		select {
		case <-ctx.Done():
			eventCh <- SSEEvent{Event: "error", Data: ctx.Err().Error()}
			return ctx.Err()
		default:
		}

		resp, err := s.provider.Complete(ctx, messages)
		if err != nil {
			eventCh <- SSEEvent{Event: "error", Data: fmt.Sprintf("provider error: %v", err)}
			return fmt.Errorf("provider complete: %w", err)
		}

		messages = append(messages, resp)

		// Send assistant message event
		eventCh <- SSEEvent{
			Event: "message",
			Data:  mustMarshal(resp),
		}

		if len(resp.ToolCalls) == 0 {
			eventCh <- SSEEvent{Event: "done", Data: "completed"}
			return nil
		}

		for _, call := range resp.ToolCalls {
			executor, ok := s.tools[call.Name]
			if !ok {
				result := agent.ToolResult{
					ToolCallID: call.ID,
					Content:    fmt.Sprintf("tool not found: %s", call.Name),
				}
				messages = append(messages, agent.Message{
					Role:       agent.RoleTool,
					Content:    result.Content,
					ToolCallID: call.ID,
				})
				eventCh <- SSEEvent{
					Event: "tool_result",
					Data:  mustMarshal(result),
				}
				continue
			}

			eventCh <- SSEEvent{
				Event: "tool_call",
				Data:  mustMarshal(call),
			}

			result, err := executor.Execute(ctx, call)
			if err != nil {
				result = agent.ToolResult{
					ToolCallID: call.ID,
					Content:    err.Error(),
				}
			}

			messages = append(messages, agent.Message{
				Role:       agent.RoleTool,
				Content:    result.Content,
				ToolCallID: call.ID,
			})

			eventCh <- SSEEvent{
				Event: "tool_result",
				Data:  mustMarshal(result),
			}
		}
	}

	eventCh <- SSEEvent{Event: "error", Data: "max iterations exceeded"}
	return fmt.Errorf("max iterations exceeded")
}

func mustMarshal(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

// SSEEvent represents a Server-Sent Event.
type SSEEvent struct {
	Event string
	Data  string
	ID    string
}

// NewSSEServer creates a new SSE server.
func NewSSEServer(addr string, agentSvc *AgentService, logger *slog.Logger) *SSEServer {
	if logger == nil {
		logger = slog.Default()
	}

	mux := http.NewServeMux()
	s := &SSEServer{
		agent:   agentSvc,
		logger:  logger,
		clients: make(map[chan []byte]bool),
	}

	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/chat", s.handleChat)

	s.server = &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	return s
}

func (s *SSEServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *SSEServer) handleChat(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Check for SSE accept header
	accept := r.Header.Get("Accept")
	if accept != "" && accept != "text/event-stream" && accept != "*/*" {
		http.Error(w, "Not acceptable", http.StatusNotAcceptable)
		return
	}

	// Parse request body
	var req struct {
		Messages []agent.Message `json:"messages"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	if len(req.Messages) == 0 {
		http.Error(w, "Messages required", http.StatusBadRequest)
		return
	}

	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // Disable nginx buffering

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming not supported", http.StatusInternalServerError)
		return
	}

	// Create event channel for this connection
	eventCh := make(chan SSEEvent, 10)
	done := r.Context().Done()

	// Send initial event
	fmt.Fprintf(w, "event: connected\ndata: {}\n\n")
	flusher.Flush()

	// Run agent in background
	go func() {
		defer close(eventCh)
		if err := s.agent.RunAgent(r.Context(), req.Messages, eventCh); err != nil {
			s.logger.Error("agent error", "error", err)
		}
	}()

	// Stream events to client
	for {
		select {
		case <-done:
			s.logger.Debug("client disconnected")
			return
		case event, ok := <-eventCh:
			if !ok {
				return
			}

			if event.Event != "" {
				fmt.Fprintf(w, "event: %s\n", event.Event)
			}
			fmt.Fprintf(w, "data: %s\n\n", event.Data)
			flusher.Flush()
		}
	}
}

// Start starts the server.
func (s *SSEServer) Start() error {
	s.logger.Info("starting SSE server", "addr", s.server.Addr)
	return s.server.ListenAndServe()
}

// StartWithContext starts the server with graceful shutdown.
func (s *SSEServer) StartWithContext(ctx context.Context) error {
	// Channel to listen for shutdown signal
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)

	// Run server in a goroutine
	go func() {
		if err := s.Start(); err != nil && err != http.ErrServerClosed {
			s.logger.Error("server error", "error", err)
		}
	}()

	// Wait for shutdown signal
	select {
	case <-stop:
		s.logger.Info("shutdown signal received")
	case <-ctx.Done():
		s.logger.Info("context cancelled")
	}

	// Graceful shutdown
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	s.logger.Info("shutting down server")
	return s.server.Shutdown(shutdownCtx)
}