# Demo Harness - Pruebas de Concepto Completadas

Este proyecto implementa las **6 PoC** descritas en la guía, todas completadas.

## Estado de las PoC

| PoC | Tema | Estado | Directorio |
|-----|------|--------|------------|
| 1 | Bucle del agente con proveedor falso | ✅ Completa | `internal/agent/` |
| 2 | Tool segura para leer archivos | ✅ Completa | `internal/tools/` |
| 3 | Subagentes en paralelo | ✅ Completa | `internal/subagent/` |
| 4 | Cliente MCP | ✅ Completa | `internal/mcp/` |
| 5 | Microservicio con streaming (SSE) | ✅ Completa | `internal/httpapi/` |
| 6 | Integración con modelo real (OpenAI-compat) | ✅ Completa | `internal/provider/openaicompat/` |

## Estructura del Proyecto

```
demo-harness/
├── cmd/
│   ├── agent-demo/         # Demo PoC 1: bucle del agente
│   ├── agentd/             # Demo PoC 5/6: servidor HTTP + SSE (producción)
│   ├── mcp-demo/           # Demo PoC 4: cliente MCP
│   ├── openrouter-demo/    # Demo PoC 6: agente con OpenRouter real
│   ├── sse-demo/           # Demo PoC 5: servidor SSE (httpapi)
│   └── subagent-demo/      # Demo PoC 3: subagentes paralelos
├── internal/
│   ├── agent/              # PoC 1: tipos, mock provider, bucle, tools
│   ├── httpapi/            # PoC 5: servidor HTTP/SSE con ResponseController, middleware, DTOs
│   ├── mcp/                # PoC 4: cliente/servidor MCP + test server
│   ├── provider/openaicompat/ # PoC 6: Provider OpenAI-compatible con reintentos, Secret type
│   ├── subagent/           # PoC 3: runner con errgroup, cancelación
│   └── tools/              # PoC 2: read_file, write_file, fetch tools
├── docs/
│   ├── poc1-agent-loop.md
│   ├── poc2-read-file-tool.md
│   ├── poc3-subagents.md
│   ├── poc4-mcp-client.md
│   ├── poc5-sse-streaming.md
│   ├── poc6-openrouter.md
│   ├── ejemplos-uso-cli.md
│   ├── future-mcp-remote-http.md
│   ├── ejercicios-poc5-mejora-futura.md
│   ├── go-para-typescript-devs.md
│   └── Guía de pruebas de concepto arnés de agente en Go.md
├── go.mod
├── go.sum
├── .env.example
└── .gitignore
```

## Comandos de Validación

```bash
# Tests con detector de carreras (todos pasan)
go test -race ./...

# Tests repetidos 20x para detectar flakiness (todos pasan)
go test -race -count=20 ./internal/...

# Linter (requiere golangci-lint)
golangci-lint run ./...

# go vet (sin avisos)
go vet ./...

# Demos interactivos
go run ./cmd/agent-demo
go run ./cmd/subagent-demo
go run ./cmd/mcp-demo
go run ./cmd/sse-demo  # En otra terminal: curl -N -X POST http://localhost:8080/chat -H 'Content-Type: application/json' -d '{"messages":[{"role":"user","content":"Hola"}]}'

# Demo PoC 6 con OpenRouter (requiere API key)
# Variables estandarizadas: LLM_* (compartidas con agentd)
# .env se carga AUTOMÁTICAMENTE desde la raíz del proyecto

# Opción 1: Archivo .env (recomendado - carga automática)
cp .env.example .env
# Edita .env con tu LLM_API_KEY
go run ./cmd/openrouter-demo

# Opción 2: Variable de entorno (override .env)
export LLM_API_KEY=sk-or-v1-...
export LLM_BASE_URL=https://openrouter.ai/api/v1
export LLM_MODEL=openrouter/free
go run ./cmd/openrouter-demo

# Compatibilidad hacia atrás (legacy): OPENROUTER_* también funciona
export OPENROUTER_API_KEY=sk-or-v1-...
go run ./cmd/openrouter-demo
```

## Qué se Implementó en Cada PoC

### PoC 1: Bucle del Agente (`internal/agent/`)
- Interfaz `Provider` mínima (1 método: `Complete`)
- `MockProvider` con respuestas preprogramadas
- `AgentLoop` con límite de iteraciones, cancelación por contexto, manejo de errores `%w`
- Tools tipadas via `ToolExecutor` interface
- 8 tests exhaustivos (simple, tools, max iter, cancel, provider error, tool not found, tool error, timeout)

### PoC 2: Tool Segura (`internal/tools/`)
- `read_file` confinada a directorio base
- Validación robusta: rutas absolutas, `..`, traversal, symlinks internos/externos
- Límite de tamaño con `io.LimitReader`
- 13 tests de seguridad (path traversal, symlinks, size limit, cancellation, etc.)

### PoC 3: Subagentes Paralelos (`internal/subagent/`)
- `Runner` con `errgroup.WithContext` + `SetLimit`
- Cancelación en cascada al primer fallo
- Dos modos: `Run` (fail-fast) y `RunWithPartialResults` (recolecta todo)
- Resultados en orden estable
- Tests con `-race -count=20` pasando

### PoC 4: Cliente MCP (`internal/mcp/`)
- Cliente JSON-RPC 2.0 sobre stdio (`os/exec`)
- Inicialización: `initialize` + `notifications/initialized`
- `ListTools`, `CallTool` con manejo de errores
- Servidor de prueba con tools: echo, fail, slow
- 5 tests de integración real (cliente + servidor binario compilado)

### PoC 5: SSE Streaming (`internal/httpapi/`)
- `Server` con endpoints `GET /health` y `POST /v1/chat`
- Eventos SSE: `message` (assistant/tool), `tool_call`, `done`, `error`
- **ResponseController** con `SetWriteDeadline` por evento (no WriteTimeout global)
- **Middleware con Unwrap()** para que ResponseController funcione a través de wrappers
- **DTOs públicos** separados del dominio (`chatRequest`, `messageEvent`, `toolCallEvent`, `errorEvent`, `doneEvent`)
- **Error code mapping**: `timeout`, `canceled`, `max_iterations`, `internal` (sin filtrar detalles)
- Validación temprana: `MaxBytesReader`, `DisallowUnknownFields`, Accept header
- Cancelación por desconexión del cliente (`r.Context().Done()`)
- Apagado graceful con `signal.NotifyContext` + `Server.Shutdown`
- **7 tests con gate pattern** (streaming incremental, cancelación, error sin filtrar, validación, health, Unwrap)
- **Ejercicios de mejora futura** documentados en `docs/ejercicios-poc5-mejora-futura.md`

### PoC 6: Integración con Modelo Real - OpenAI-compatible (`internal/provider/openaicompat/`)
- `Provider` implementa `agent.Provider` (compatibilidad total PoC 1)
- Compatible con OpenRouter, LiteLLM proxy, o cualquier API OpenAI-compatible
- **Function Calling/Tools**: pasa definiciones JSON Schema, modelo ejecuta tools
- **Streaming SSE**: canales para deltas de contenido y tool calls incrementales
- **Tipo `Secret` seguro**: API key nunca aparece en logs, JSON, errores, ni formatting
- **Reintentos robustos**: backoff exponencial + jitter + `Retry-After`, solo en 429/5xx/red
- **Config por env vars**: `LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`, `MaxRetries`, `Timeout`, `RetryBaseDelay`
- **Selector `PROVIDER`**: alterna entre `scripted` (mock) y `openai` (real) sin cambiar código
- **Tests unitarios completos** con `httptest` (protocolo, reintentos, cancelación, key leak) - no requieren API key
- **Lectura acotada**: `LimitReader` 4MiB respuesta, 512B error body

### Tools disponibles (`internal/tools/`)
| Tool | Extensiones | Descripción |
|------|-------------|-------------|
| `read_file` | `.txt`, `.md`, `.markdown` | Lectura segura con límites de tamaño |
| `write_file` | `.txt`, `.md`, `.markdown` | Escritura segura, overwrite configurable |
| `csv_file` | `.csv` | **Nueva** - Lectura/escritura CSV con delimitador configurable, headers, límites de filas |
| `fetch` | N/A | HTTP/HTTPS a APIs públicas con allow/block list, timeouts |

## Calidad

- ✅ `go test -race ./...` - Sin data races
- ✅ `go test -race -count=20 ./internal/...` - Sin flakiness
- ✅ `go vet ./...` - Sin avisos
- ✅ Errores siempre envueltos con `%w`
- ✅ `context.Context` como primer parámetro en todo
- ✅ Mocks primero, modelo real después
- ✅ README por PoC en `docs/poc*.md`
- ✅ **Ejercicios de mejora futura** (8 items) documentados en `docs/ejercicios-poc5-mejora-futura.md`