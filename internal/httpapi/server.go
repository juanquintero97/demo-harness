// Package httpapi provides an HTTP server with SSE streaming for the agent.
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"demo-harness/internal/agent"
)

// ProviderFunc allows using a function as a provider
type ProviderFunc func(ctx context.Context, history []agent.Message) (agent.Message, error)

func (f ProviderFunc) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	return f(ctx, history)
}

func NewProviderFunc(f func(ctx context.Context, history []agent.Message) (agent.Message, error)) ProviderFunc {
	return ProviderFunc(f)
}

// --- Public DTOs (separated from domain types) ---

type chatRequest struct {
	Messages []agent.Message `json:"messages"`
}

type messageEvent struct {
	Role       string   `json:"role"`
	Content    string   `json:"content,omitempty"`
	ToolCalls  []string `json:"tool_calls,omitempty"` // only tool names
	ToolCallID string   `json:"tool_call_id,omitempty"`
}

type toolCallEvent struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type toolResultEvent struct {
	ToolCallID string `json:"tool_call_id"`
	Content    string `json:"content"`
}

type errorEvent struct {
	Code string `json:"code"`
}

type doneEvent struct{}

// NewAgentFunc creates an AgentRunner for a request, wiring the onMessage callback.
type NewAgentFunc func(onMessage func(agent.Message)) *AgentRunner

// --- Server Configuration ---

type ServerConfig struct {
	NewAgent       NewAgentFunc
	Logger         *slog.Logger
	MaxBody        int64
	RequestTimeout time.Duration
}

func DefaultServerConfig() ServerConfig {
	return ServerConfig{
		Logger:         slog.Default(),
		MaxBody:        1 << 20, // 1 MiB
		RequestTimeout: 2 * time.Minute,
	}
}

// --- Agent Runner (adapts agent loop for HTTP) ---

// AgentRunner wraps the agent loop for HTTP handling.
type AgentRunner struct {
	provider agent.Provider
	tools    map[string]agent.ToolExecutor
	maxIter  int
	logger   *slog.Logger
}

// NewAgentRunner creates a new agent runner.
func NewAgentRunner(provider agent.Provider, tools map[string]agent.ToolExecutor, maxIter int, logger *slog.Logger) *AgentRunner {
	if maxIter <= 0 {
		maxIter = 10
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &AgentRunner{
		provider: provider,
		tools:    tools,
		maxIter:  maxIter,
		logger:   logger,
	}
}

// Run executes the agent loop and calls onMessage for each message.
func (r *AgentRunner) Run(ctx context.Context, initialMessages []agent.Message, onMessage func(agent.Message)) error {
	messages := make([]agent.Message, len(initialMessages))
	copy(messages, initialMessages)

	for i := 0; i < r.maxIter; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}

		resp, err := r.provider.Complete(ctx, messages)
		if err != nil {
			return fmt.Errorf("provider complete: %w", err)
		}

		messages = append(messages, resp)
		onMessage(resp)

		if len(resp.ToolCalls) == 0 {
			return nil
		}

		for _, call := range resp.ToolCalls {
			executor, ok := r.tools[call.Name]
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
				onMessage(agent.Message{
					Role:       agent.RoleTool,
					Content:    result.Content,
					ToolCallID: call.ID,
				})
				continue
			}

			// Emit tool call event
			onMessage(agent.Message{
				Role:       "tool_call",
				Content:    "",
				ToolCalls:  []agent.ToolCall{call},
				ToolCallID: call.ID,
			})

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

			// Emit tool result event
			onMessage(agent.Message{
				Role:       agent.RoleTool,
				Content:    result.Content,
				ToolCallID: call.ID,
			})
		}
	}

	return fmt.Errorf("max iterations exceeded")
}

// --- SSE Stream ---

const writeTimeout = 10 * time.Second

type sseStream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

func newSSEStream(w http.ResponseWriter) (*sseStream, error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")

	s := &sseStream{w: w, rc: http.NewResponseController(w)}
	if err := s.rc.Flush(); err != nil {
		return nil, fmt.Errorf("sse: response does not support flush: %w", err)
	}
	return s, nil
}

func (s *sseStream) send(event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("sse: encode event %q: %w", event, err)
	}

	if err := s.rc.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("sse: set write deadline: %w", err)
	}

	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return fmt.Errorf("sse: write event %q: %w", event, err)
	}

	if err := s.rc.Flush(); err != nil {
		return fmt.Errorf("sse: flush event %q: %w", event, err)
	}
	return nil
}

// --- Error Code Mapping (no internal details leak) ---

func errorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, agent.ErrMaxIterationsExceeded):
		return "max_iterations"
	default:
		return "internal"
	}
}

// --- Request Logging Middleware ---

type ctxKey struct{}

func loggerFrom(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok {
		return l
	}
	return fallback
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap is essential for ResponseController to work through middleware
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func requestLog(base *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		logger := base.With("request_id", newRequestID(), "method", r.Method, "path", r.URL.Path)
		ctx := context.WithValue(r.Context(), ctxKey{}, logger)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))

		logger.Info("request completed",
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds())
	})
}

// --- Server ---

type Server struct {
	config ServerConfig
	mux    *http.ServeMux
}

func NewServer(config ServerConfig) *Server {
	if config.Logger == nil {
		config.Logger = slog.Default()
	}
	if config.MaxBody == 0 {
		config.MaxBody = 1 << 20
	}
	if config.RequestTimeout == 0 {
		config.RequestTimeout = 2 * time.Minute
	}
	if config.NewAgent == nil {
		panic("NewAgent is required")
	}

	s := &Server{
		config: config,
		mux:    http.NewServeMux(),
	}

	s.mux.Handle("GET /health", http.HandlerFunc(s.handleHealth))
	s.mux.Handle("POST /v1/chat", http.HandlerFunc(s.handleChat))

	// Wrap with logging middleware
	s.mux.Handle("/", requestLog(config.Logger, s.mux))

	return s
}

func (s *Server) Handler() http.Handler {
	return s.mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	logger := loggerFrom(r.Context(), s.config.Logger)

	// Limit body size and validate JSON before opening stream
	r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var req chatRequest
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	if len(req.Messages) == 0 {
		http.Error(w, "messages required", http.StatusBadRequest)
		return
	}

	// Check Accept header
	accept := r.Header.Get("Accept")
	if accept != "" && accept != "text/event-stream" && accept != "*/*" {
		http.Error(w, "not acceptable", http.StatusNotAcceptable)
		return
	}

	stream, err := newSSEStream(w)
	if err != nil {
		logger.Error("streaming not supported", "error", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	// Request timeout context
	ctx, cancel := context.WithTimeout(r.Context(), s.config.RequestTimeout)
	defer cancel()

	// Create agent runner with observer
	runner := s.config.NewAgent(func(m agent.Message) {
		if err := s.emitMessage(stream, m); err != nil {
			logger.Warn("failed to write event, cancelling", "error", err)
			cancel()
		}
	})

	// Run agent
	if err := runner.Run(ctx, req.Messages, func(m agent.Message) {
		if err := s.emitMessage(stream, m); err != nil {
			logger.Warn("failed to write event, cancelling", "error", err)
			cancel()
		}
	}); err != nil {
		logger.Error("agent error", "error", err)
		if serr := stream.send("error", errorEvent{Code: errorCode(err)}); serr != nil {
			logger.Debug("failed to send error event", "error", serr)
		}
		return
	}

	if err := stream.send("done", doneEvent{}); err != nil {
		logger.Debug("failed to send done event", "error", err)
	}
}

func (s *Server) emitMessage(stream *sseStream, m agent.Message) error {
	switch m.Role {
	case agent.RoleAssistant:
		if len(m.ToolCalls) > 0 {
			// Assistant message with tool calls
			toolNames := make([]string, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				toolNames[i] = tc.Name
			}
			return stream.send("message", messageEvent{
				Role:       string(agent.RoleAssistant),
				Content:    m.Content,
				ToolCalls:  toolNames,
				ToolCallID: m.ToolCallID,
			})
		}
		// Regular assistant message
		return stream.send("message", messageEvent{
			Role:       string(agent.RoleAssistant),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		})

	case agent.RoleTool:
		return stream.send("message", messageEvent{
			Role:       string(agent.RoleTool),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		})

	case "tool_call":
		// Special internal role for tool calls
		if len(m.ToolCalls) > 0 {
			tc := m.ToolCalls[0]
			args, _ := json.Marshal(string(tc.Arguments))
			return stream.send("tool_call", toolCallEvent{
				ID:        tc.ID,
				Name:      tc.Name,
				Arguments: string(args),
			})
		}

	default:
		// Unknown role, send as generic message
		return stream.send("message", messageEvent{
			Role:    string(m.Role),
			Content: m.Content,
		})
	}
	return nil
}