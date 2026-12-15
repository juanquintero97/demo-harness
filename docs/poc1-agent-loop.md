# PoC 1: Bucle del agente con proveedor falso

## Qué se probó

Se implementó el núcleo de un agente conversacional en Go:
- **Interfaz `Provider`** mínima con un único método `Complete(ctx, messages) -> (Message, error)`
- **`MockProvider`** que devuelve respuestas preprogramadas para tests deterministas
- **Bucle `AgentLoop`** que itera: pide al modelo → ejecuta tools → repite, con:
  - Límite configurable de iteraciones (previene bucles infinitos)
  - Cancelación por `context.Context` en cada iteración
  - Manejo de errores del proveedor y de tools con envoltura `%w`
  - Registro de tools tipado (`map[string]ToolExecutor`)

## Qué se aprendió

1. **Interfaces implícitas en Go**: El consumidor (bucle) define la interfaz `Provider`, no el proveedor. Esto permite mocks triviales y desacoplamiento total.

2. **`context.Context` como primer parámetro**: Obligatorio para cancelación y timeouts. El bucle lo verifica en cada iteración y lo propaga a tools.

3. **Envoltura de errores con `%w`**: Permite `errors.Is` y `errors.As` aguas abajo. El bucle envuelve errores del proveedor y tools.

4. **Tests de tabla y subtests**: Cobertura de casos: conversación simple, con tools, límite de iteraciones, cancelación, error de proveedor, tool inexistente, tool que falla, timeout.

5. **Detector de carreras (`-race`)**: Todos los tests pasan con `go test -race -count=20`, sin goroutines huérfanas ni accesos concurrentes no protegidos.

6. **Mock primero**: Toda la lógica se desarrolla y prueba sin API key real. El proveedor real se enchufa después implementando la misma interfaz.

## Qué quedó pendiente

- [ ] Proveedor real (OpenAI, Anthropic, etc.) implementando `Provider`
- [ ] Streaming de respuestas del modelo (para PoC 5)
- [ ] Métricas/observabilidad en el bucle (tokens, latencia, etc.)
- [ ] Persistencia de historial de conversación

## Cómo ejecutarlo

```bash
# Tests con detector de carreras
go test -race -v ./internal/agent/...

# Tests repetidos para detectar flakiness
go test -race -count=20 ./internal/agent/...

# Linter (requiere golangci-lint instalado)
golangci-lint run ./internal/agent/...

# Demo interactiva
go run ./cmd/agent-demo
```

## Estructura de archivos

```
internal/agent/
├── types.go           # Tipos del dominio (Message, ToolCall, ToolResult, Provider interface)
├── mock_provider.go   # MockProvider para tests
├── loop.go            # AgentLoop con config, límite de iteraciones, cancelación
├── tools.go           # ToolExecutors de ejemplo (Echo, Fail)
└── loop_test.go       # Tests exhaustivos (8 casos)

cmd/agent-demo/
└── main.go            # Demo de línea de comandos
```