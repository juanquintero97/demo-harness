// Package tools provides HTTP fetch tool for accessing public APIs.
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"demo-harness/internal/agent"
)

// FetchConfig configures the fetch tool.
type FetchConfig struct {
	Timeout       time.Duration
	MaxBodySize   int64
	AllowedDomains []string // Empty = allow all
	BlockedDomains []string
	AllowedSchemes  []string // Default: https, http
}

// DefaultFetchConfig returns a safe default configuration.
func DefaultFetchConfig() FetchConfig {
	return FetchConfig{
		Timeout:       30 * time.Second,
		MaxBodySize:   5 * 1024 * 1024, // 5 MB
		AllowedSchemes: []string{"https", "http"},
	}
}

// NewFetchTool creates a fetch tool with the given configuration.
func NewFetchTool(config FetchConfig) ToolDefinition {
	return ToolDefinition{
		Name:        "fetch",
		Description: "Fetch content from a public HTTP/HTTPS API or URL. Returns response body as text.",
		Parameters: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"url": map[string]any{
					"type":        "string",
					"description": "The URL to fetch (must be HTTP or HTTPS)",
				},
				"method": map[string]any{
					"type":        "string",
					"description": "HTTP method (GET, POST, etc.)",
					"default":     "GET",
				},
				"headers": map[string]any{
					"type":        "object",
					"description": "Optional HTTP headers",
					"additionalProperties": map[string]any{"type": "string"},
				},
				"body": map[string]any{
					"type":        "string",
					"description": "Optional request body for POST/PUT",
				},
			},
			"required": []string{"url"},
		},
		Executor: &fetchExecutor{config: config},
	}
}

type fetchExecutor struct {
	config FetchConfig
	client *http.Client
}

func (e *fetchExecutor) Execute(ctx context.Context, call agent.ToolCall) (agent.ToolResult, error) {
	var args struct {
		URL     string            `json:"url"`
		Method  string            `json:"method"`
		Headers map[string]string `json:"headers"`
		Body    string            `json:"body"`
	}
	if err := parseArguments(call.Arguments, &args); err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid arguments: %v", err),
		}, nil
	}

	// Validate URL
	parsedURL, err := url.Parse(args.URL)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid URL: %v", err),
		}, nil
	}

	// Check scheme
	schemeAllowed := false
	for _, s := range e.config.AllowedSchemes {
		if parsedURL.Scheme == s {
			schemeAllowed = true
			break
		}
	}
	if !schemeAllowed {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("scheme not allowed: %s (allowed: %v)", parsedURL.Scheme, e.config.AllowedSchemes),
		}, nil
	}

	// Check blocked domains
	for _, blocked := range e.config.BlockedDomains {
		if strings.EqualFold(parsedURL.Host, blocked) || strings.HasSuffix(parsedURL.Host, "."+blocked) {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("domain blocked: %s", parsedURL.Host),
			}, nil
		}
	}

	// Check allowed domains (if specified)
	if len(e.config.AllowedDomains) > 0 {
		domainAllowed := false
		for _, allowed := range e.config.AllowedDomains {
			if strings.EqualFold(parsedURL.Host, allowed) || strings.HasSuffix(parsedURL.Host, "."+allowed) {
				domainAllowed = true
				break
			}
		}
		if !domainAllowed {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("domain not in allowed list: %s", parsedURL.Host),
			}, nil
		}
	}

	// Create HTTP client with timeout
	if e.client == nil {
		e.client = &http.Client{Timeout: e.config.Timeout}
	}

	// Create request
	var bodyReader io.Reader
	if args.Body != "" {
		bodyReader = strings.NewReader(args.Body)
	}

	req, err := http.NewRequestWithContext(ctx, args.Method, args.URL, bodyReader)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to create request: %v", err),
		}, nil
	}

	// Set headers
	for k, v := range args.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "demo-harness/1.0")
	}

	// Execute request
	resp, err := e.client.Do(req)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("request failed: %v", err),
		}, nil
	}
	defer resp.Body.Close()

	// Read response with size limit
	var reader io.Reader = resp.Body
	if e.config.MaxBodySize > 0 {
		reader = io.LimitReader(resp.Body, e.config.MaxBodySize)
	}

	body, err := io.ReadAll(reader)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("failed to read response: %v", err),
		}, nil
	}

	// Try to parse as JSON for pretty output
	var jsonBody any
	contentStr := string(body)
	if json.Unmarshal(body, &jsonBody) == nil {
		if pretty, err := json.MarshalIndent(jsonBody, "", "  "); err == nil {
			contentStr = string(pretty)
		}
	}

	return agent.ToolResult{
		ToolCallID: call.ID,
		Content:    fmt.Sprintf("Status: %d\n\n%s", resp.StatusCode, contentStr),
	}, nil
}