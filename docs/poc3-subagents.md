# PoC 3: Subagentes en paralelo

## Qué se probó

Se implementó un runner de subagentes con:
- **Ejecución paralela** con concurrencia limitada (`errgroup.SetLimit`)
- **Cancelación en cascada**: si uno falla, `errgroup.WithContext` cancela a los demás
- **Resultados ordenados**: devuelve resultados en el mismo orden que las configs de entrada
- **Dos modos**: `Run` (falla rápido) y `RunWithPartialResults` (recoge todo)
- **Tests deterministas** sin `time.Sleep` innecesarios, pasan con `-race -count=20`

## Qué se aprendió

1. **`golang.org/x/sync/errgroup`**: La forma idiomática de manejar grupos de goroutines con cancelación. `WithContext` propaga cancelación automáticamente; `SetLimit` limita concurrencia.

2. **Variable del bucle en Go 1.22+**: Cada iteración tiene su propia copia. En Go < 1.22 había que hacer `i := i` dentro del bucle. Los tests verifican que no hay captura accidental.

3. **Orden estable de resultados**: Se usa `idx := i` y un slice pre-allocado con mutex para escribir en posición, manteniendo el orden de configs aunque la completitud sea distinta.

4. **Tests con `-race -count=20`**: El test `TestRunner_RaceDetector` ejecuta 100 iteraciones de 20 tareas concurrentes. Pasar 20 veces da confianza de ausencia de data races.

5. **Cancelación real vs timeout**: Tests distinguen `context.Canceled` (fallo de otro) vs `context.DeadlineExceeded` (timeout global).

6. **Sin goroutines huérfanas**: `errgroup.Wait()` asegura que todas terminan (o son canceladas) antes de retornar.

## Qué quedó pendiente

- [ ] Integración con el bucle del agente (PoC 1) para subagentes reales
- [ ] Métricas de tiempo por subagente
- [ ] Reintentos con backoff para tareas transitorias
- [ ] Agregación de resultados tipada (no `any`)

## Cómo ejecutarlo

```bash
# Tests con detector de carreras
go test -race -v ./internal/subagent/...

# Tests repetidos para detectar flakiness (20 veces)
go test -race -count=20 ./internal/subagent/...

# Linter
golangci-lint run ./internal/subagent/...

# Demo interactiva
go run ./cmd/subagent-demo
```

## Estructura de archivos

```
internal/subagent/
├── runner.go        # Runner, SubAgentConfig, Result, Run/RunWithPartialResults
├── runner_test.go   # 12 tests (éxito, fallo+cancela, límite concurrencia, timeout, race)

cmd/subagent-demo/
└── main.go          # 3 demos: éxito, fallo+cascada, límite concurrencia
```