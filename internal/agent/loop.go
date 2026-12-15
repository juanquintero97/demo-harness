// Package agent implements the core agent loop.
package agent

import (
	"context"
	"errors"
	"fmt"
)

// DefaultMaxIterations is the default maximum number of iterations for the agent loop.
const DefaultMaxIterations = 10

// ErrMaxIterationsExceeded is returned when the agent loop exceeds the maximum iterations.
var ErrMaxIterationsExceeded = errors.New("agent: maximum iterations exceeded")

// AgentLoopConfig configures the agent loop behavior.
type AgentLoopConfig struct {
	Provider     Provider
	MaxIterations int
	Tools        map[string]ToolExecutor
}

// ToolExecutor defines the interface for executing a tool.
type ToolExecutor interface {
	Execute(ctx context.Context, call ToolCall) (ToolResult, error)
}

// AgentLoop runs the core agent loop: ask model, execute tools, repeat.
func AgentLoop(ctx context.Context, config AgentLoopConfig, initialMessages []Message) ([]Message, error) {
	if config.Provider == nil {
		return nil, errors.New("agent: provider is required")
	}

	maxIter := config.MaxIterations
	if maxIter <= 0 {
		maxIter = DefaultMaxIterations
	}

	messages := make([]Message, len(initialMessages))
	copy(messages, initialMessages)

	for i := 0; i < maxIter; i++ {
		// Check for context cancellation at the start of each iteration
		select {
		case <-ctx.Done():
			return messages, ctx.Err()
		default:
		}

		// Ask the model for the next response
		resp, err := config.Provider.Complete(ctx, messages)
		if err != nil {
			return messages, fmt.Errorf("provider complete: %w", err)
		}

		// Add the model's response to the conversation
		messages = append(messages, resp)

		// If no tool calls, we're done
		if len(resp.ToolCalls) == 0 {
			return messages, nil
		}

		// Execute each tool call
		for _, call := range resp.ToolCalls {
			executor, ok := config.Tools[call.Name]
			if !ok {
				// Tool not found - return error as tool result
				result := ToolResult{
					ToolCallID: call.ID,
					Error:      fmt.Sprintf("tool not found: %s", call.Name),
				}
				messages = append(messages, Message{
					Role:       RoleTool,
					Content:    result.Error,
					ToolCallID: call.ID,
				})
				continue
			}

			result, err := executor.Execute(ctx, call)
			if err != nil {
				result = ToolResult{
					ToolCallID: call.ID,
					Content:    err.Error(),
					Error:      err.Error(),
				}
			}

			messages = append(messages, Message{
				Role:       RoleTool,
				Content:    result.Content,
				ToolCallID: call.ID,
			})
		}
	}

	return messages, ErrMaxIterationsExceeded
}