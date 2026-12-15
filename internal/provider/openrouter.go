// Package provider implements real LLM providers for the agent.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"demo-harness/internal/agent"
)

// OpenRouterConfig holds configuration for the OpenRouter provider.
type OpenRouterConfig struct {
	APIKey     string
	BaseURL    string
	Model      string
	HTTPClient *http.Client
	Tools      []ToolDefinition // Available tools for the model
}

// ToolDefinition describes a tool available to the model.
type ToolDefinition struct {
	Name        string
	Description string
	Parameters  map[string]any // JSON Schema
}

// DefaultOpenRouterConfig returns config from environment variables.
// Loads .env file from current directory or parent directories if not already loaded.
func DefaultOpenRouterConfig() OpenRouterConfig {
	// Load .env file (silently ignores if not found)
	_ = loadEnvFile()

	return OpenRouterConfig{
		APIKey:  os.Getenv("OPENROUTER_API_KEY"),
		BaseURL: getEnvOrDefault("OPENROUTER_BASE_URL", "https://openrouter.ai/api/v1"),
		Model:   getEnvOrDefault("OPENROUTER_MODEL", "openrouter/free"),
		HTTPClient: &http.Client{
			Timeout: 60 * time.Second,
		},
	}
}

// loadEnvFile loads .env from current dir or walks up to find it
func loadEnvFile() error {
	// Check if already loaded via environment
	if os.Getenv("OPENROUTER_API_KEY") != "" {
		return nil
	}

	// Try to find .env file starting from current directory
	dir, err := os.Getwd()
	if err != nil {
		return err
	}

	for {
		envPath := filepath.Join(dir, ".env")
		if _, err := os.Stat(envPath); err == nil {
			// Found .env, load it (overrides existing env vars)
			return godotenv.Overload(envPath)
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			break // Reached filesystem root
		}
		dir = parent
	}

	return nil // No .env found, that's OK
}

func getEnvOrDefault(key, defaultValue string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return defaultValue
}

// OpenRouterProvider implements agent.Provider using OpenRouter API (OpenAI-compatible).
type OpenRouterProvider struct {
	config OpenRouterConfig
}

// NewOpenRouterProvider creates a new OpenRouter provider.
func NewOpenRouterProvider(config OpenRouterConfig) (*OpenRouterProvider, error) {
	if config.APIKey == "" {
		return nil, errors.New("OPENROUTER_API_KEY environment variable is required")
	}
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}
	return &OpenRouterProvider{config: config}, nil
}

// Complete implements agent.Provider - non-streaming completion.
func (p *OpenRouterProvider) Complete(ctx context.Context, messages []agent.Message) (agent.Message, error) {
	reqBody := p.buildRequest(messages, false)
	
	resp, err := p.doRequest(ctx, reqBody)
	if err != nil {
		return agent.Message{}, fmt.Errorf("openrouter request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return agent.Message{}, p.parseError(resp.StatusCode, body)
	}

	var result openRouterResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return agent.Message{}, fmt.Errorf("decode response: %w", err)
	}

	if len(result.Choices) == 0 {
		return agent.Message{}, errors.New("no choices in response")
	}

	choice := result.Choices[0]
	return agent.Message{
		Role:      agent.RoleAssistant,
		Content:   choice.Message.Content,
		ToolCalls: p.convertToolCalls(choice.Message.ToolCalls),
	}, nil
}

// CompleteStream implements streaming completion (for PoC 5 SSE).
// Returns a channel that yields message deltas.
func (p *OpenRouterProvider) CompleteStream(ctx context.Context, messages []agent.Message) (<-chan agent.Message, <-chan error) {
	msgCh := make(chan agent.Message, 10)
	errCh := make(chan error, 1)

	go func() {
		defer close(msgCh)
		defer close(errCh)

		reqBody := p.buildRequest(messages, true)
		resp, err := p.doRequest(ctx, reqBody)
		if err != nil {
			errCh <- fmt.Errorf("openrouter stream request: %w", err)
			return
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			errCh <- p.parseError(resp.StatusCode, body)
			return
		}

		reader := resp.Body
		scanner := newSSEScanner(reader)

		var accumulatedContent strings.Builder
		var toolCalls []agent.ToolCall

		for scanner.Scan() {
			select {
			case <-ctx.Done():
				errCh <- ctx.Err()
				return
			default:
			}

			data := scanner.Bytes()
			if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
				continue
			}

			var chunk openRouterStreamChunk
			if err := json.Unmarshal(data, &chunk); err != nil {
				continue // Skip malformed chunks
			}

			if len(chunk.Choices) == 0 {
				continue
			}

			delta := chunk.Choices[0].Delta
			if delta.Content != "" {
				accumulatedContent.WriteString(delta.Content)
				msgCh <- agent.Message{
					Role:    agent.RoleAssistant,
					Content: delta.Content,
				}
			}

			// Handle tool calls in streaming
			for _, tc := range delta.ToolCalls {
				if tc.Index >= len(toolCalls) {
					toolCalls = append(toolCalls, agent.ToolCall{
						ID:       tc.ID,
						Name:     tc.Function.Name,
						Arguments: json.RawMessage(tc.Function.Arguments),
					})
				} else {
					// Append to existing tool call arguments
					existing := toolCalls[tc.Index]
					var args map[string]any
					json.Unmarshal(existing.Arguments, &args)
					var newArgs map[string]any
					json.Unmarshal([]byte(tc.Function.Arguments), &newArgs)
					for k, v := range newArgs {
						args[k] = v
					}
					updated, _ := json.Marshal(args)
					toolCalls[tc.Index] = agent.ToolCall{
						ID:       existing.ID,
						Name:     existing.Name,
						Arguments: updated,
					}
				}
			}

			if chunk.Choices[0].FinishReason != "" {
				// Final message with complete content and tool calls
				msgCh <- agent.Message{
					Role:      agent.RoleAssistant,
					Content:   accumulatedContent.String(),
					ToolCalls: toolCalls,
				}
				return
			}
		}

		if err := scanner.Err(); err != nil {
			errCh <- fmt.Errorf("stream scan: %w", err)
		}
	}()

	return msgCh, errCh
}

func (p *OpenRouterProvider) buildRequest(messages []agent.Message, stream bool) []byte {
	req := openRouterRequest{
		Model:    p.config.Model,
		Messages: p.convertMessages(messages),
		Stream:   stream,
	}

	// Add tools if configured
	if len(p.config.Tools) > 0 {
		req.Tools = make([]openRouterTool, len(p.config.Tools))
		for i, t := range p.config.Tools {
			req.Tools[i] = openRouterTool{
				Type: "function",
				Function: openRouterFunctionDef{
					Name:        t.Name,
					Description: t.Description,
					Parameters:  t.Parameters,
				},
			}
		}
		req.ToolChoice = "auto"
	}

	data, _ := json.Marshal(req)
	return data
}

func (p *OpenRouterProvider) convertMessages(messages []agent.Message) []openRouterMessage {
	result := make([]openRouterMessage, 0, len(messages))
	for _, m := range messages {
		om := openRouterMessage{
			Role:    string(m.Role),
			Content: m.Content,
		}
		if m.Role == agent.RoleTool {
			om.Role = "tool"
			om.ToolCallID = m.ToolCallID
		}
		if len(m.ToolCalls) > 0 {
			om.ToolCalls = make([]openRouterToolCall, len(m.ToolCalls))
			for i, tc := range m.ToolCalls {
				om.ToolCalls[i] = openRouterToolCall{
					ID:   tc.ID,
					Type: "function",
					Function: openRouterFunction{
						Name:      tc.Name,
						Arguments: string(tc.Arguments),
					},
				}
			}
		}
		result = append(result, om)
	}
	return result
}

func (p *OpenRouterProvider) convertToolCalls(tcs []openRouterToolCall) []agent.ToolCall {
	if len(tcs) == 0 {
		return nil
	}
	result := make([]agent.ToolCall, len(tcs))
	for i, tc := range tcs {
		result[i] = agent.ToolCall{
			ID:       tc.ID,
			Name:     tc.Function.Name,
			Arguments: json.RawMessage(tc.Function.Arguments),
		}
	}
	return result
}

func (p *OpenRouterProvider) doRequest(ctx context.Context, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", p.config.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.config.APIKey)
	req.Header.Set("HTTP-Referer", "https://github.com/demo-harness")
	req.Header.Set("X-Title", "demo-harness")

	return p.config.HTTPClient.Do(req)
}

func (p *OpenRouterProvider) parseError(statusCode int, body []byte) error {
	var apiErr openRouterError
	if err := json.Unmarshal(body, &apiErr); err == nil && apiErr.Error.Message != "" {
		return fmt.Errorf("openrouter API error (%d): %s", statusCode, apiErr.Error.Message)
	}
	return fmt.Errorf("openrouter HTTP %d: %s", statusCode, string(body))
}

// --- Request/Response Types ---

type openRouterRequest struct {
	Model       string              `json:"model"`
	Messages    []openRouterMessage `json:"messages"`
	Stream      bool                `json:"stream"`
	Tools       []openRouterTool    `json:"tools,omitempty"`
	ToolChoice  string              `json:"tool_choice,omitempty"`
}

type openRouterTool struct {
	Type     string                `json:"type"`
	Function openRouterFunctionDef `json:"function"`
}

type openRouterFunctionDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

type openRouterMessage struct {
	Role         string               `json:"role"`
	Content      string               `json:"content"`
	ToolCallID   string               `json:"tool_call_id,omitempty"`
	ToolCalls    []openRouterToolCall `json:"tool_calls,omitempty"`
}

type openRouterToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openRouterFunction `json:"function"`
}

type openRouterFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openRouterResponse struct {
	Choices []openRouterChoice `json:"choices"`
}

type openRouterChoice struct {
	Message      openRouterMessage `json:"message"`
	FinishReason string            `json:"finish_reason"`
}

type openRouterStreamChunk struct {
	Choices []openRouterStreamChoice `json:"choices"`
}

type openRouterStreamChoice struct {
	Delta        openRouterDelta `json:"delta"`
	FinishReason string          `json:"finish_reason"`
}

type openRouterDelta struct {
	Content   string                   `json:"content"`
	ToolCalls []openRouterStreamToolCall `json:"tool_calls"`
}

type openRouterStreamToolCall struct {
	Index    int                    `json:"index"`
	ID       string                 `json:"id"`
	Type     string                 `json:"type"`
	Function openRouterStreamFunction `json:"function"`
}

type openRouterStreamFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openRouterError struct {
	Error openRouterErrorDetail `json:"error"`
}

type openRouterErrorDetail struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

// --- SSE Scanner for streaming ---

type sseScanner struct {
	reader io.Reader
	buf    []byte
	err    error
}

func newSSEScanner(r io.Reader) *sseScanner {
	return &sseScanner{reader: r}
}

func (s *sseScanner) Scan() bool {
	if s.err != nil {
		return false
	}

	// Read until we find "data: " prefix
	buf := make([]byte, 4096)
	for {
		n, err := s.reader.Read(buf)
		if err != nil {
			s.err = err
			return false
		}
		s.buf = append(s.buf, buf[:n]...)

		// Look for complete SSE event (ending with \n\n)
		for {
			idx := bytes.Index(s.buf, []byte("\n\n"))
			if idx == -1 {
				break
			}
			event := s.buf[:idx]
			s.buf = s.buf[idx+2:]

			// Parse event lines
			lines := bytes.Split(event, []byte("\n"))
			for _, line := range lines {
				if bytes.HasPrefix(line, []byte("data: ")) {
					data := bytes.TrimPrefix(line, []byte("data: "))
					if len(data) > 0 {
						s.buf = data
						return true
					}
				}
			}
		}
	}
}

func (s *sseScanner) Bytes() []byte {
	return s.buf
}

func (s *sseScanner) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}