// Package main demonstrates the subagent runner with parallel execution and cancellation.
package main

import (
	"context"
	"fmt"
	"log"
	"sync"
	"time"

	"demo-harness/internal/subagent"
)

func main() {
	fmt.Println("=== Demostración de subagentes en paralelo ===")
	fmt.Println()

	// Demo 1: Ejecución exitosa de múltiples tareas
	fmt.Println("--- Demo 1: Todas las tareas completan exitosamente ---")
	runner := subagent.NewRunner(3)

	tasks := []subagent.SubAgentConfig{
		{
			Name: "analizador-codigo",
			Fn: func(ctx context.Context, input any) (any, error) {
				fmt.Println("  [analizador-codigo] Iniciando análisis...")
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}
				fmt.Println("  [analizador-codigo] Análisis completado")
				return map[string]any{"issues": 3, "complexity": "medium"}, nil
			},
			Input: "src/main.go",
		},
		{
			Name: "ejecutor-tests",
			Fn: func(ctx context.Context, input any) (any, error) {
				fmt.Println("  [ejecutor-tests] Ejecutando tests...")
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(150 * time.Millisecond):
				}
				fmt.Println("  [ejecutor-tests] Tests completados")
				return map[string]any{"passed": 42, "failed": 0}, nil
			},
			Input: "./...",
		},
		{
			Name: "generador-docs",
			Fn: func(ctx context.Context, input any) (any, error) {
				fmt.Println("  [generador-docs] Generando documentación...")
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(80 * time.Millisecond):
				}
				fmt.Println("  [generador-docs] Documentación generada")
				return map[string]any{"pages": 5}, nil
			},
			Input: "internal/",
		},
	}

	ctx := context.Background()
	results, err := runner.Run(ctx, tasks)
	if err != nil {
		log.Fatalf("Error: %v", err)
	}

	fmt.Println("\nResultados:")
	for _, r := range results {
		fmt.Printf("  %s: %v (error: %v)\n", r.Name, r.Output, r.Error)
	}

	fmt.Println()

	// Demo 2: Una tarea falla, las demás se cancelan
	fmt.Println("--- Demo 2: Una tarea falla, cancelación en cascada ---")
	runner2 := subagent.NewRunner(3)

	var startCount, cancelCount int
	var mu sync.Mutex

	tasks2 := []subagent.SubAgentConfig{
		{
			Name: "tarea-lenta-1",
			Fn: func(ctx context.Context, input any) (any, error) {
				mu.Lock()
				startCount++
				mu.Unlock()
				fmt.Println("  [tarea-lenta-1] Iniciando...")
				select {
				case <-ctx.Done():
					mu.Lock()
					cancelCount++
					mu.Unlock()
					fmt.Println("  [tarea-lenta-1] Cancelada")
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					fmt.Println("  [tarea-lenta-1] Completada")
					return "resultado-lento-1", nil
				}
			},
			Input: nil,
		},
		{
			Name: "tarea-rapida-falla",
			Fn: func(ctx context.Context, input any) (any, error) {
				mu.Lock()
				startCount++
				mu.Unlock()
				fmt.Println("  [tarea-rapida-falla] Iniciando...")
				time.Sleep(50 * time.Millisecond)
				fmt.Println("  [tarea-rapida-falla] ¡Falla intencionalmente!")
				return nil, fmt.Errorf("error simulado en tarea rápida")
			},
			Input: nil,
		},
		{
			Name: "tarea-lenta-2",
			Fn: func(ctx context.Context, input any) (any, error) {
				mu.Lock()
				startCount++
				mu.Unlock()
				fmt.Println("  [tarea-lenta-2] Iniciando...")
				select {
				case <-ctx.Done():
					mu.Lock()
					cancelCount++
					mu.Unlock()
					fmt.Println("  [tarea-lenta-2] Cancelada")
					return nil, ctx.Err()
				case <-time.After(500 * time.Millisecond):
					fmt.Println("  [tarea-lenta-2] Completada")
					return "resultado-lento-2", nil
				}
			},
			Input: nil,
		},
	}

	ctx2 := context.Background()
	results2, err := runner2.Run(ctx2, tasks2)
	fmt.Printf("\nError devuelto: %v\n", err)
	fmt.Printf("Tareas iniciadas: %d, Tareas canceladas: %d\n", startCount, cancelCount)
	fmt.Println("\nResultados:")
	for _, r := range results2 {
		fmt.Printf("  %s: output=%v error=%v\n", r.Name, r.Output, r.Error)
	}

	fmt.Println()

	// Demo 3: Límite de concurrencia
	fmt.Println("--- Demo 3: Límite de concurrencia (máx 2 simultáneas) ---")
	runner3 := subagent.NewRunner(2)

	var concurrent, maxConcurrent int
	var mu3 sync.Mutex

	tasks3 := make([]subagent.SubAgentConfig, 5)
	for i := 0; i < 5; i++ {
		idx := i
		tasks3[i] = subagent.SubAgentConfig{
			Name: fmt.Sprintf("tarea-%d", idx+1),
			Fn: func(ctx context.Context, input any) (any, error) {
				mu3.Lock()
				concurrent++
				if concurrent > maxConcurrent {
					maxConcurrent = concurrent
				}
				mu3.Unlock()

				fmt.Printf("  [tarea-%d] Iniciando (concurrentes: %d)\n", idx+1, concurrent)
				select {
				case <-ctx.Done():
					mu3.Lock()
					concurrent--
					mu3.Unlock()
					return nil, ctx.Err()
				case <-time.After(100 * time.Millisecond):
				}

				mu3.Lock()
				concurrent--
				mu3.Unlock()
				fmt.Printf("  [tarea-%d] Completada\n", idx+1)
				return fmt.Sprintf("resultado-%d", idx+1), nil
			},
			Input: nil,
		}
	}

	ctx3 := context.Background()
	results3, err := runner3.Run(ctx3, tasks3)
	if err != nil {
		log.Fatalf("Error: %v", err)
	}

	fmt.Printf("\nMáximo concurrentes observado: %d (límite: 2)\n", maxConcurrent)
	fmt.Println("Resultados:")
	for _, r := range results3 {
		fmt.Printf("  %s: %v\n", r.Name, r.Output)
	}

	fmt.Println()
	fmt.Println("=== Demostración completada ===")
}