// Package tools provides HTTP fetch tool for accessing public APIs securely.
package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"demo-harness/internal/agent"
)

// FetchConfig configures the fetch tool.
type FetchConfig struct {
	Timeout        time.Duration
	MaxBodySize    int64
	AllowedDomains []string // Empty = allow all (or strict whitelist)
	BlockedDomains []string
	AllowedSchemes []string // Default: https, http
	AllowLocalhost  bool    // Allow localhost/127.0.0.1/::1 (for tests)
}

// DefaultFetchConfig returns a safe default configuration.
func DefaultFetchConfig() FetchConfig {
	return FetchConfig{
		Timeout:        30 * time.Second,
		MaxBodySize:    5 * 1024 * 1024, // 5 MB
		AllowedSchemes: []string{"https", "http"},
	}
}

// NewFetchTool creates a fetch tool with the given configuration.
func NewFetchTool(config FetchConfig) ToolDefinition {
	if len(config.AllowedSchemes) == 0 {
		config.AllowedSchemes = []string{"https", "http"}
	}
	if config.Timeout <= 0 {
		config.Timeout = 30 * time.Second
	}
	if config.MaxBodySize <= 0 {
		config.MaxBodySize = 5 * 1024 * 1024
	}

	client := newSafeClient(config.Timeout, config)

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
		Executor: &fetchExecutor{config: config, client: client},
	}
}

func newSafeClient(timeout time.Duration, cfg FetchConfig) *http.Client {
	validateURL := func(u *url.URL) error {
		schemeAllowed := false
		for _, s := range cfg.AllowedSchemes {
			if u.Scheme == s {
				schemeAllowed = true
				break
			}
		}
		if !schemeAllowed {
			return fmt.Errorf("scheme not allowed: %s", u.Scheme)
		}

		hostname := strings.ToLower(u.Hostname())
		if hostname == "" {
			return errors.New("empty hostname")
		}

		// Block local hostnames directly
		if hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1" || hostname == "169.254.169.254" {
			return fmt.Errorf("access to local/metadata address not allowed: %s", hostname)
		}

		for _, blocked := range cfg.BlockedDomains {
			blocked = strings.ToLower(blocked)
			if hostname == blocked || strings.HasSuffix(hostname, "."+blocked) {
				return fmt.Errorf("domain blocked: %s", hostname)
			}
		}

		if len(cfg.AllowedDomains) > 0 {
			domainAllowed := false
			for _, allowed := range cfg.AllowedDomains {
				allowed = strings.ToLower(allowed)
				if hostname == allowed || strings.HasSuffix(hostname, "."+allowed) {
					domainAllowed = true
					break
				}
			}
			if !domainAllowed {
				return fmt.Errorf("domain not in allowed list: %s", hostname)
			}
		}
		return nil
	}

	allowLocalhost := cfg.AllowLocalhost
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if allowLocalhost && isLocalIP(host) {
				return nil
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
				ip.IsUnspecified() || ip.IsMulticast() {
				return fmt.Errorf("destination IP not allowed (SSRF protection): %s", host)
			}
			return nil
		},
	}

	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: dialer.DialContext},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("too many redirects")
			}
			return validateURL(req.URL)
		},
	}
}

// isLocalIP reports whether the hostname is a literal loopback/private address.
func isLocalIP(hostname string) bool {
	if _, err := netip.ParseAddr(hostname); err == nil {
		ip := netip.MustParseAddr(hostname)
		return ip.IsLoopback() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() ||
			ip.IsMulticast() || ip.IsPrivate()
	}
	return false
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

	if args.Method == "" {
		args.Method = "GET"
	}

	parsedURL, err := url.Parse(args.URL)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("invalid URL: %v", err),
		}, nil
	}

	// Validate initial URL against scheme, blocked/allowed domains, and local IPs
	hostname := strings.ToLower(parsedURL.Hostname())
	if !e.config.AllowLocalhost && (isLocalIP(hostname) || hostname == "169.254.169.254") {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("access to local/metadata address not allowed: %s", hostname),
		}, nil
	}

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
			Error:      fmt.Sprintf("scheme not allowed: %s", parsedURL.Scheme),
		}, nil
	}

	host := strings.ToLower(parsedURL.Host)
	for _, blocked := range e.config.BlockedDomains {
		b := strings.ToLower(blocked)
		if host == b || hostname == b || strings.HasSuffix(hostname, "."+b) {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("domain blocked: %s", hostname),
			}, nil
		}
	}

	if len(e.config.AllowedDomains) > 0 {
		domainAllowed := false
		for _, allowed := range e.config.AllowedDomains {
			a := strings.ToLower(allowed)
			if host == a || hostname == a || strings.HasSuffix(hostname, "."+a) {
				domainAllowed = true
				break
			}
		}
		if !domainAllowed {
			return agent.ToolResult{
				ToolCallID: call.ID,
				Error:      fmt.Sprintf("domain not in allowed list: %s", hostname),
			}, nil
		}
	}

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

	for k, v := range args.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", "demo-harness/1.0")
	}

	resp, err := e.client.Do(req)
	if err != nil {
		return agent.ToolResult{
			ToolCallID: call.ID,
			Error:      fmt.Sprintf("request failed: %v", err),
		}, nil
	}
	defer func() { _ = resp.Body.Close() }()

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