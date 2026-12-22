// Package openaicompat provides an OpenAI-compatible provider implementation.
package openaicompat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"demo-harness/internal/agent"
)

const (
	maxResponseBytes  = 4 << 20  // 4 MiB
	maxErrorBodyBytes = 512      // truncate error bodies
)

var (
	// ErrEmptyResponse is returned when the provider returns no choices
	ErrEmptyResponse = errors.New("openaicompat: response contains no choices")
	// ErrMissingConfig is returned when required config fields are missing
	ErrMissingConfig = errors.New("openaicompat: BaseURL, APIKey, and Model are required")
)

// APIError represents an HTTP error response from the provider
type APIError struct {
	Status int
	Body   string // truncated
}

func (e *APIError) Error() string {
	return fmt.Sprintf("openaicompat: provider returned %d: %s", e.Status, e.Body)
}

// Config holds provider configuration
type Config struct {
	BaseURL        string        // e.g., https://openrouter.ai/api/v1
	APIKey         Secret
	Model          string
	MaxRetries     int           // additional retries after first attempt
	Timeout        time.Duration // deadline per attempt (default 60s)
	RetryBaseDelay time.Duration // base delay between retries (default 500ms)
}

// Provider implements agent.Provider. It is stateless and safe for concurrent use.
type Provider struct {
	cfg    Config
	client *http.Client
	tools  []wireTool
}

// New creates a new Provider with the given configuration and tool specs.
func New(cfg Config, specs []ToolSpec) (*Provider, error) {
	if cfg.BaseURL == "" || cfg.APIKey == "" || cfg.Model == "" {
		return nil, ErrMissingConfig
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 60 * time.Second
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = 500 * time.Millisecond
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	tools := make([]wireTool, 0, len(specs))
	for _, s := range specs {
		tools = append(tools, wireTool{Type: "function", Function: wireFunction(s)})
	}

	return &Provider{
		cfg:    cfg,
		client: &http.Client{Timeout: cfg.Timeout},
		tools:  tools,
	}, nil
}

// Complete implements agent.Provider - non-streaming completion.
func (p *Provider) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	body, err := json.Marshal(chatRequest{
		Model:    p.cfg.Model,
		Messages: toWire(history),
		Tools:    p.tools,
	})
	if err != nil {
		return agent.Message{}, fmt.Errorf("openaicompat: encode request: %w", err)
	}

	var lastErr error
	var retryAfter time.Duration
	for attempt := 0; attempt <= p.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			if err := sleep(ctx, p.backoff(attempt, retryAfter)); err != nil {
				return agent.Message{}, err
			}
		}
		data, ra, err := p.doOnce(ctx, body)
		if err == nil {
			return decode(data)
		}
		if ctx.Err() != nil { // cancelled or deadline exceeded: don't retry
			return agent.Message{}, ctx.Err()
		}
		if !retryable(err) {
			return agent.Message{}, err
		}
		lastErr, retryAfter = err, ra
	}
	return agent.Message{}, fmt.Errorf("openaicompat: retries exhausted: %w", lastErr)
}

// CompleteStream implements streaming completion (for SSE).
func (p *Provider) CompleteStream(ctx context.Context, history []agent.Message) (<-chan agent.Message, <-chan error) {
	msgCh := make(chan agent.Message, 10)
	errCh := make(chan error, 1)

	go func() {
		defer close(msgCh)
		defer close(errCh)

		body, err := json.Marshal(chatRequest{
			Model:    p.cfg.Model,
			Messages: toWire(history),
			Tools:    p.tools,
			Stream:   true,
		})
		if err != nil {
			errCh <- fmt.Errorf("openaicompat: encode stream request: %w", err)
			return
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			errCh <- fmt.Errorf("openaicompat: create stream request: %w", err)
			return
		}
		req.Header.Set("Authorization", "Bearer "+string(p.cfg.APIKey))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")

		resp, err := p.client.Do(req)
		if err != nil {
			errCh <- fmt.Errorf("openaicompat: send stream request: %w", err)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
			body := string(data)
			if len(body) > maxErrorBodyBytes {
				body = strings.ToValidUTF8(body[:maxErrorBodyBytes], "") + "..."
			}
			errCh <- &APIError{Status: resp.StatusCode, Body: body}
			return
		}

		scanner := newSSEScanner(resp.Body)

		var accumulatedContent strings.Builder
		var toolCalls []agent.ToolCall
		argAccumulators := make(map[int]*strings.Builder)

		// Helper to get or create accumulator for an index
		getAccumulator := func(idx int) *strings.Builder {
			if _, ok := argAccumulators[idx]; !ok {
				argAccumulators[idx] = &strings.Builder{}
			}
			return argAccumulators[idx]
		}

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

			var chunk streamChunk
			if err := json.Unmarshal(data, &chunk); err != nil {
				continue // skip malformed chunks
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
				// Arguments arrive as text fragments; accumulate all fragments
				// for this index and parse the complete JSON at the end.
				if tc.Index >= len(toolCalls) {
					toolCalls = append(toolCalls, agent.ToolCall{
						ID:       tc.ID,
						Name:     tc.Function.Name,
						Arguments: nil,
					})
				}
				acc := getAccumulator(tc.Index)
				acc.WriteString(tc.Function.Arguments)
			}

			if chunk.Choices[0].FinishReason != "" {
				// Parse accumulated arguments into complete JSON for each tool call
				for i := range toolCalls {
					if argStr := argAccumulators[i]; argStr != nil {
						argsJSON := json.RawMessage(argStr.String())
						toolCalls[i].Arguments = argsJSON
					}
				}
				msgCh <- agent.Message{
					Role:      agent.RoleAssistant,
					Content:   accumulatedContent.String(),
					ToolCalls: toolCalls,
				}
				return
			}
		}

		if err := scanner.Err(); err != nil {
			errCh <- fmt.Errorf("openaicompat: stream scan: %w", err)
		}
	}()

	return msgCh, errCh
}

// doOnce makes a single HTTP attempt and returns body, retry-after, and error.
func (p *Provider) doOnce(ctx context.Context, body []byte) ([]byte, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return nil, 0, fmt.Errorf("openaicompat: create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+string(p.cfg.APIKey)) // only place key becomes text
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("openaicompat: send request: %w", err)
	}

	data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, 0, fmt.Errorf("openaicompat: read response: %w", readErr)
	}
	if closeErr != nil {
		return nil, 0, fmt.Errorf("openaicompat: close response: %w", closeErr)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		bodyStr := string(data)
		if len(bodyStr) > maxErrorBodyBytes {
			bodyStr = strings.ToValidUTF8(bodyStr[:maxErrorBodyBytes], "") + "..."
		}
		return nil, parseRetryAfter(resp.Header.Get("Retry-After")), &APIError{Status: resp.StatusCode, Body: bodyStr}
	}
	return data, 0, nil
}

// retryable returns true if the error is worth retrying.
func retryable(err error) bool {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status == http.StatusTooManyRequests || apiErr.Status >= 500
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

// parseRetryAfter parses the Retry-After header (seconds).
func parseRetryAfter(v string) time.Duration {
	secs, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || secs < 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// backoff calculates the delay for the given attempt number.
func (p *Provider) backoff(attempt int, retryAfter time.Duration) time.Duration {
	// base, 2x, 4x... up to 64x (attempt-1 capped at 6)
	d := p.cfg.RetryBaseDelay << min(attempt-1, 6)
	d = min(d, 30*time.Second)
	// jitter up to 25%
	d += time.Duration(rand.Int64N(int64(d)/4 + 1))
	if retryAfter > d {
		d = min(retryAfter, time.Minute)
	}
	return d
}

// sleep waits for the duration or until context is cancelled.
func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// toWire converts domain messages to wire format.
func toWire(history []agent.Message) []wireMessage {
	out := make([]wireMessage, 0, len(history))
	for _, m := range history {
		wm := wireMessage{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
		for _, tc := range m.ToolCalls {
			args := string(tc.Arguments)
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
				ID:       tc.ID,
				Type:     "function",
				Function: wireFunctionCall{Name: tc.Name, Arguments: args},
			})
		}
		out = append(out, wm)
	}
	return out
}

// decode converts wire response to domain message.
func decode(data []byte) (agent.Message, error) {
	var resp chatResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return agent.Message{}, fmt.Errorf("openaicompat: invalid JSON response: %w", err)
	}
	if len(resp.Choices) == 0 {
		return agent.Message{}, ErrEmptyResponse
	}
	m := resp.Choices[0].Message
	out := agent.Message{Role: agent.RoleAssistant, Content: m.Content}
	for _, tc := range m.ToolCalls {
		args := tc.Function.Arguments
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		out.ToolCalls = append(out.ToolCalls, agent.ToolCall{
			ID:        tc.ID,
			Name:      tc.Function.Name,
			Arguments: json.RawMessage(args),
		})
	}
	return out, nil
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

	buf := make([]byte, 4096)
	for {
		n, err := s.reader.Read(buf)
		if err != nil {
			s.err = err
			return false
		}
		s.buf = append(s.buf, buf[:n]...)

		for {
			idx := bytes.Index(s.buf, []byte("\n\n"))
			if idx == -1 {
				break
			}
			event := s.buf[:idx]
			s.buf = s.buf[idx+2:]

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