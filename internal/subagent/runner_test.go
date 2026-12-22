// Package subagent tests parallel subagent execution with cancellation.
package subagent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRunner_Success(t *testing.T) {
	runner := NewRunner(3)

	var wg sync.WaitGroup

	tasks := []SubAgentConfig{
		{
			Name: "task-1",
			Fn: func(ctx context.Context, input any) (any, error) {
				wg.Add(1)
				defer wg.Done()
				time.Sleep(10 * time.Millisecond)
				return "result-1", nil
			},
			Input: nil,
		},
		{
			Name: "task-2",
			Fn: func(ctx context.Context, input any) (any, error) {
				wg.Add(1)
				defer wg.Done()
				time.Sleep(20 * time.Millisecond)
				return "result-2", nil
			},
			Input: nil,
		},
		{
			Name: "task-3",
			Fn: func(ctx context.Context, input any) (any, error) {
				wg.Add(1)
				defer wg.Done()
				time.Sleep(5 * time.Millisecond)
				return "result-3", nil
			},
			Input: nil,
		},
	}

	ctx := context.Background()
	results, err := runner.Run(ctx, tasks)

	if err != nil {
		t.Fatalf("Expected no error, got: %v", err)
	}

	if len(results) != 3 {
		t.Fatalf("Expected 3 results, got %d", len(results))
	}

	// Results should be in order of configs, not completion order
	expected := []string{"result-1", "result-2", "result-3"}
	for i, exp := range expected {
		if results[i].Output != exp {
			t.Errorf("Result %d: expected %s, got %v", i, exp, results[i].Output)
		}
		if results[i].Error != nil {
			t.Errorf("Result %d: unexpected error: %v", i, results[i].Error)
		}
	}
}

func TestRunner_OneFails_CancelsOthers(t *testing.T) {
	runner := NewRunner(3)

	var startCount atomic.Int32
	var cancelCount atomic.Int32

	tasks := []SubAgentConfig{
		{
			Name: "slow-success",
			Fn: func(ctx context.Context, input any) (any, error) {
				startCount.Add(1)
				select {
				case <-ctx.Done():
					cancelCount.Add(1)
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return "slow-result", nil
				}
			},
			Input: nil,
		},
		{
			Name: "fast-fail",
			Fn: func(ctx context.Context, input any) (any, error) {
				startCount.Add(1)
				time.Sleep(10 * time.Millisecond)
				return nil, errors.New("intentional failure")
			},
			Input: nil,
		},
		{
			Name: "another-slow",
			Fn: func(ctx context.Context, input any) (any, error) {
				startCount.Add(1)
				select {
				case <-ctx.Done():
					cancelCount.Add(1)
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return "another-slow-result", nil
				}
			},
			Input: nil,
		},
	}

	ctx := context.Background()
	results, err := runner.Run(ctx, tasks)

	if err == nil {
		t.Fatal("Expected error due to failure, got nil")
	}

	// Should have started all 3, but 2 should be cancelled
	if startCount.Load() != 3 {
		t.Errorf("Expected all 3 tasks to start, got %d", startCount.Load())
	}

	if cancelCount.Load() != 2 {
		t.Errorf("Expected 2 tasks to be cancelled, got %d", cancelCount.Load())
	}

	// Results should show one error, two cancelled
	errorCount := 0
	cancelledCount := 0
	for _, r := range results {
		if r.Error != nil {
			if errors.Is(r.Error, context.Canceled) {
				cancelledCount++
			} else {
				errorCount++
			}
		}
	}

	if errorCount != 1 {
		t.Errorf("Expected 1 actual error, got %d", errorCount)
	}
	if cancelledCount != 2 {
		t.Errorf("Expected 2 cancelled, got %d", cancelledCount)
	}
}

func TestRunner_ConcurrencyLimit(t *testing.T) {
	runner := NewRunner(2) // Max 2 concurrent

	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32

	tasks := []SubAgentConfig{
		{Name: "t1", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t2", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t3", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t4", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t5", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
	}

	ctx := context.Background()
	_, err := runner.Run(ctx, tasks)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if maxConcurrent.Load() > 2 {
		t.Errorf("Max concurrent exceeded limit: got %d", maxConcurrent.Load())
	}
}

func makeConcurrentTask(current, max *atomic.Int32, duration time.Duration) SubAgentFunc {
	return func(ctx context.Context, input any) (any, error) {
		n := current.Add(1)
		for {
			m := max.Load()
			if n > m {
				max.CompareAndSwap(m, n)
			} else {
				break
			}
		}
		select {
		case <-ctx.Done():
			current.Add(-1)
			return nil, ctx.Err()
		case <-time.After(duration):
			current.Add(-1)
			return "done", nil
		}
	}
}

func TestRunner_ContextCancellation(t *testing.T) {
	runner := NewRunner(3)

	tasks := []SubAgentConfig{
		{
			Name: "task-1",
			Fn: func(ctx context.Context, input any) (any, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return "result", nil
				}
			},
			Input: nil,
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // Cancel immediately

	_, err := runner.Run(ctx, tasks)

	if err == nil {
		t.Fatal("Expected context cancellation error, got nil")
	}

	if !errors.Is(err, context.Canceled) {
		t.Errorf("Expected context.Canceled, got %v", err)
	}
}

func TestRunner_ContextTimeout(t *testing.T) {
	runner := NewRunner(3)

	tasks := []SubAgentConfig{
		{
			Name: "slow-task",
			Fn: func(ctx context.Context, input any) (any, error) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return "result", nil
				}
			},
			Input: nil,
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()

	time.Sleep(20 * time.Millisecond) // Ensure timeout fires

	_, err := runner.Run(ctx, tasks)

	if err == nil {
		t.Fatal("Expected timeout error, got nil")
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Expected context.DeadlineExceeded, got %v", err)
	}
}

func TestRunner_RunWithPartialResults(t *testing.T) {
	runner := NewRunner(3)

	tasks := []SubAgentConfig{
		{Name: "success-1", Fn: func(ctx context.Context, input any) (any, error) { return "ok1", nil }, Input: nil},
		{Name: "fail", Fn: func(ctx context.Context, input any) (any, error) { return nil, errors.New("failed") }, Input: nil},
		{Name: "success-2", Fn: func(ctx context.Context, input any) (any, error) { return "ok2", nil }, Input: nil},
	}

	ctx := context.Background()
	results, err := runner.RunWithPartialResults(ctx, tasks)

	if err == nil {
		t.Fatal("Expected error (one task failed), got nil")
	}

	if len(results) != 3 {
		t.Fatalf("Expected 3 results, got %d", len(results))
	}

	// All three should have results
	if results[0].Output != "ok1" {
		t.Errorf("Task 0: expected 'ok1', got %v", results[0].Output)
	}
	if results[1].Error == nil {
		t.Error("Task 1: expected error, got nil")
	}
	if results[2].Output != "ok2" {
		t.Errorf("Task 2: expected 'ok2', got %v", results[2].Output)
	}
}

func TestRunner_ZeroConcurrency_DefaultsToOne(t *testing.T) {
	runner := NewRunner(0)

	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32

	tasks := []SubAgentConfig{
		{Name: "t1", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t2", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
	}

	ctx := context.Background()
	_, err := runner.Run(ctx, tasks)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if maxConcurrent.Load() != 1 {
		t.Errorf("Expected max concurrent 1 (default), got %d", maxConcurrent.Load())
	}
}

func TestRunner_NegativeConcurrency_DefaultsToOne(t *testing.T) {
	runner := NewRunner(-5)

	var concurrent atomic.Int32
	var maxConcurrent atomic.Int32

	tasks := []SubAgentConfig{
		{Name: "t1", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
		{Name: "t2", Fn: makeConcurrentTask(&concurrent, &maxConcurrent, 50*time.Millisecond), Input: nil},
	}

	ctx := context.Background()
	_, err := runner.Run(ctx, tasks)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if maxConcurrent.Load() != 1 {
		t.Errorf("Expected max concurrent 1 (default), got %d", maxConcurrent.Load())
	}
}

func TestSimpleRunner(t *testing.T) {
	tasks := []SubAgentFunc{
		func(ctx context.Context, input any) (any, error) { return "a", nil },
		func(ctx context.Context, input any) (any, error) { return "b", nil },
	}
	inputs := []any{"in1", "in2"}

	ctx := context.Background()
	results, err := SimpleRunner(ctx, 2, tasks, inputs)

	if err != nil {
		t.Fatalf("Unexpected error: %v", err)
	}

	if len(results) != 2 {
		t.Fatalf("Expected 2 results, got %d", len(results))
	}

	if results[0].Output != "a" || results[1].Output != "b" {
		t.Errorf("Unexpected outputs: %v, %v", results[0].Output, results[1].Output)
	}
}

func TestSimpleRunner_LengthMismatch(t *testing.T) {
	tasks := []SubAgentFunc{
		func(ctx context.Context, input any) (any, error) { return "a", nil },
	}
	inputs := []any{"in1", "in2"}

	ctx := context.Background()
	_, err := SimpleRunner(ctx, 2, tasks, inputs)

	if err == nil {
		t.Fatal("Expected error for length mismatch, got nil")
	}
}

func TestRunner_RaceDetector(t *testing.T) {
	// This test is designed to be run with -race flag
	// It runs multiple times to increase chance of detecting races
	runner := NewRunner(10)

	for i := 0; i < 100; i++ {
		tasks := make([]SubAgentConfig, 20)
		for j := range tasks {
			idx := j
			tasks[j] = SubAgentConfig{
				Name:  "task",
				Fn:    func(ctx context.Context, input any) (any, error) { return idx, nil },
				Input: nil,
			}
		}

		ctx := context.Background()
		results, err := runner.Run(ctx, tasks)
		if err != nil {
			t.Fatalf("Iteration %d: unexpected error: %v", i, err)
		}
		if len(results) != 20 {
			t.Fatalf("Iteration %d: expected 20 results, got %d", i, len(results))
		}
	}
}
func TestRunner_RealErrorNotContextCancellation(t *testing.T) {
	// Test that the actual error from a failed subagent is returned, not context.Canceled
	runner := NewRunner(2)

	tasks := []SubAgentConfig{
		{
			Name: "failing",
			Fn: func(ctx context.Context, input any) (any, error) {
				return nil, errors.New("intentional failure")
			},
			Input: nil,
		},
		{
			Name: "slow",
			Fn: func(ctx context.Context, input any) (any, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
			Input: nil,
		},
	}

	_, err := runner.Run(context.Background(), tasks)
	if err == nil {
		t.Fatal("Expected error")
	}
	if !strings.Contains(err.Error(), "intentional failure") {
		t.Errorf("Expected error to contain 'intentional failure', got: %s", err.Error())
	}
}
