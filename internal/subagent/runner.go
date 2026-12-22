// Package subagent provides parallel subagent execution with cancellation.
package subagent

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"golang.org/x/sync/errgroup"
)

// SubAgentFunc defines a subagent task: receives context and input, returns output or error.
type SubAgentFunc func(ctx context.Context, input any) (any, error)

// SubAgentConfig configures a subagent execution.
type SubAgentConfig struct {
	// Name identifies this subagent for logging/debugging
	Name string
	// Fn is the function to execute
	Fn SubAgentFunc
	// Input is the input data for this subagent
	Input any
}

// Result holds the result of a subagent execution.
type Result struct {
	Name  string
	Output any
	Error  error
}

// Runner executes multiple subagents in parallel with limited concurrency and cancellation.
type Runner struct {
	maxConcurrency int
}

// NewRunner creates a new subagent runner with the given max concurrency.
func NewRunner(maxConcurrency int) *Runner {
	if maxConcurrency <= 0 {
		maxConcurrency = 1
	}
	return &Runner{
		maxConcurrency: maxConcurrency,
	}
}

// Run executes all subagents in parallel, returning results in the same order as configs.
// If any subagent fails, all others are cancelled via context.
func (r *Runner) Run(ctx context.Context, configs []SubAgentConfig) ([]Result, error) {
	// Create an errgroup with context cancellation
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(r.maxConcurrency)

	results := make([]Result, len(configs))
	var mu sync.Mutex

	for i, config := range configs {
		idx := i
		cfg := config

		g.Go(func() error {
			output, err := cfg.Fn(ctx, cfg.Input)

			mu.Lock()
			results[idx] = Result{
				Name:   cfg.Name,
				Output: output,
				Error:  err,
			}
			mu.Unlock()

			return err
		})
	}

	if err := g.Wait(); err != nil {
		// Return the actual first error from results (not the context
		// cancellation that errgroup may wrap), so the cause is visible.
		var firstErr error
		for _, r := range results {
			if r.Error != nil {
				firstErr = r.Error
				break
			}
		}
		if firstErr == nil {
			firstErr = err // fallback if no specific error recorded
		}
		return results, fmt.Errorf("subagent failed: %w", firstErr)
	}

	return results, nil
}

// RunWithPartialResults is like Run but returns all results even if some fail.
// The error returned indicates if any subagent failed.
func (r *Runner) RunWithPartialResults(ctx context.Context, configs []SubAgentConfig) ([]Result, error) {
	g, ctx := errgroup.WithContext(ctx)
	g.SetLimit(r.maxConcurrency)

	results := make([]Result, len(configs))
	var mu sync.Mutex
	var firstErr error
	var errMu sync.Mutex

	for i, config := range configs {
		idx := i
		cfg := config

		g.Go(func() error {
			output, err := cfg.Fn(ctx, cfg.Input)

			mu.Lock()
			results[idx] = Result{
				Name:   cfg.Name,
				Output: output,
				Error:  err,
			}
			mu.Unlock()

			if err != nil {
				errMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				errMu.Unlock()
			}

			return err // Still return error to trigger cancellation of others
		})
	}

	_ = g.Wait() // Ignore error, we collect all results

	return results, firstErr
}

// SimpleRunner provides a simpler interface for running subagents without full config.
func SimpleRunner(ctx context.Context, maxConcurrency int, tasks []SubAgentFunc, inputs []any) ([]Result, error) {
	if len(tasks) != len(inputs) {
		return nil, errors.New("tasks and inputs length mismatch")
	}

	configs := make([]SubAgentConfig, len(tasks))
	for i := range tasks {
		configs[i] = SubAgentConfig{
			Name:  fmt.Sprintf("task-%d", i),
			Fn:    tasks[i],
			Input: inputs[i],
		}
	}

	return NewRunner(maxConcurrency).Run(ctx, configs)
}