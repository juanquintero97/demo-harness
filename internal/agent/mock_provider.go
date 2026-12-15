// Package agent provides a mock provider for testing the agent loop.
package agent

import (
	"context"
	"errors"
	"sync"
)

// MockProvider is a test provider that returns pre-programmed responses.
type MockProvider struct {
	mu        sync.Mutex
	responses []Message
	callCount int
	err       error
}

// NewMockProvider creates a new mock provider with the given responses.
func NewMockProvider(responses []Message) *MockProvider {
	return &MockProvider{
		responses: responses,
	}
}

// SetError configures the mock to return an error on the next call.
func (m *MockProvider) SetError(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

// Complete returns the next pre-programmed response.
func (m *MockProvider) Complete(ctx context.Context, messages []Message) (Message, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	// Check for context cancellation
	select {
	case <-ctx.Done():
		return Message{}, ctx.Err()
	default:
	}

	if m.err != nil {
		err := m.err
		m.err = nil // Reset after one use
		return Message{}, err
	}

	if m.callCount >= len(m.responses) {
		return Message{}, errors.New("mock provider: no more responses programmed")
	}

	resp := m.responses[m.callCount]
	m.callCount++
	return resp, nil
}

// CallCount returns the number of times Complete was called.
func (m *MockProvider) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.callCount
}