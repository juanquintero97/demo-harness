// Package provider tests the OpenRouter provider.
package provider

import (
	"context"
	"os"
	"testing"

	"demo-harness/internal/agent"
)

func TestOpenRouterProvider_Integration(t *testing.T) {
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		t.Skip("OPENROUTER_API_KEY not set, skipping integration test")
	}

	config := DefaultOpenRouterConfig()
	provider, err := NewOpenRouterProvider(config)
	if err != nil {
		t.Fatalf("Failed to create provider: %v", err)
	}

	ctx := context.Background()
	messages := []agent.Message{
		{Role: agent.RoleUser, Content: "Say 'hello from openrouter' in exactly 3 words"},
	}

	resp, err := provider.Complete(ctx, messages)
	if err != nil {
		t.Fatalf("Complete failed: %v", err)
	}

	t.Logf("Response: %s", resp.Content)
	if resp.Content == "" {
		t.Error("Expected non-empty response")
	}
}

func TestOpenRouterProvider_Streaming(t *testing.T) {
	apiKey := os.Getenv("OPENROUTER_API_KEY")
	if apiKey == "" {
		t.Skip("OPENROUTER_API_KEY not set, skipping integration test")
	}

	config := DefaultOpenRouterConfig()
	provider, err := NewOpenRouterProvider(config)
	if err != nil {
		t.Fatalf("Failed to create provider: %v", err)
	}

	ctx := context.Background()
	messages := []agent.Message{
		{Role: agent.RoleUser, Content: "Count from 1 to 5, one number per message"},
	}

	msgCh, errCh := provider.CompleteStream(ctx, messages)

	var received []string
	for {
		select {
		case msg, ok := <-msgCh:
			if !ok {
				t.Logf("Stream closed, received %d chunks", len(received))
				return
			}
			received = append(received, msg.Content)
			t.Logf("Chunk: %s", msg.Content)
		case err := <-errCh:
			if err != nil {
				t.Fatalf("Stream error: %v", err)
			}
			return
		}
	}
}