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

## Servidor HTTP de Producción (`agentd`)

El binario `agentd` expone una API REST con Server-Sent Events (SSE) en `http://127.0.0.1:8080`.

### Endpoints

| Endpoint | Método | Descripción |
|----------|--------|-------------|
| `/health` | GET | Health check |
| `/v1/chat` | POST | Chat con streaming SSE |

### Ejecutar el servidor

```bash
# Mock provider (sin API key, para testing)
PROVIDER=scripted go run ./cmd/agentd

# Proveedor real (OpenRouter, LiteLLM, etc.) - .env carga automático
cp .env.example .env
# Edita .env con: LLM_BASE_URL, LLM_API_KEY, LLM_MODEL
PROVIDER=openai go run ./cmd/agentd
```

### Probar con curl

**Health check:**
```bash
curl http://127.0.0.1:8080/health
# {"status":"ok"}
```

**Chat con streaming (SSE):**
```bash
curl -N -X POST http://127.0.0.1:8080/v1/chat \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -d '{"messages":[{"role":"user","content":"Lee README.md y resume en 3 líneas"}]}'
```

> **Importante:** Usa `-N` / `--no-buffer` para desactivar buffering y ver los eventos SSE en tiempo real.

**Ejemplo con tools (fetch + write_file):**
```bash
curl -N -X POST http://127.0.0.1:8080/v1/chat \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -d '{
    "messages": [
      {"role": "user", "content": "Haz estas 3 cosas:
1. Fetch a https://api-colombia.com/api/v1/Region
2. Fetch a https://api-colombia.com/api/v1/Department
3. Escribe report.md con cruce de departamentos por región"}
    ]
  }'
```

### Probar con Postman

1. **Crear request:**
   - Method: `POST`
   - URL: `http://127.0.0.1:8080/v1/chat`
   - Headers:
     - `Content-Type: application/json`
     - `Accept: text/event-stream`
   - Body → raw → JSON:
   ```json
   {
     "messages": [
       {"role": "user", "content": "Lee README.md y resume en 3 líneas"}
     ]
   }
   ```

2. **Enviar y ver respuesta SSE:** Postman muestra los eventos incrementalmente en la pestaña "Response".

### Formato de eventos SSE

```
event: message
data: {"role":"assistant","content":"Hola","tool_calls":[],"tool_call_id":""}

event: tool_call
data: {"id":"call_1","name":"read_file","arguments":"\"{\\\"path\\\":\\\"README.md\\\"}\""}

event: message
data: {"role":"tool","content":"Contenido del archivo...","tool_call_id":"call_1"}

event: message
data: {"role":"assistant","content":"Resumen...","tool_calls":[],"tool_call_id":""}

event: done
data: {}
```

### Variables de entorno para `agentd`

| Variable | Default | Descripción |
|----------|---------|-------------|
| `ADDR` | `127.0.0.1:8080` | Dirección de escucha |
| `PROVIDER` | `scripted` | `scripted` (mock) o `openai` (real) |
| `LLM_BASE_URL` | - | Base URL del proveedor (OpenRouter, etc.) |
| `LLM_API_KEY` | - | **Requerido para `openai`** |
| `LLM_MODEL` | - | Modelo a usar |

### Notas importantes

- **Dominios permitidos para `fetch`:** `api-colombia.com`, `httpbin.org`, `jsonplaceholder.typicode.com`, `openrouter.ai`
- **Bloqueados:** `localhost`, `127.0.0.1`, `0.0.0.0`, `169.254.169.254` (protección SSRF)
- **Timeout de request:** 2 minutos (configurable en `ServerConfig`)
- **El `.env` se carga automáticamente** desde la raíz del proyecto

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
| `fetch` | N/A | HTTP/HTTPS a APIs públicas con allow/block list, timeouts, protección SSRF (IPs privadas, redirecciones limitadas) |

## Calidad

- ✅ `go test -race ./...` - Sin data races
- ✅ `go test -race -count=20 ./internal/...` - Sin flakiness
- ✅ `go vet ./...` - Sin avisos
- ✅ `golangci-lint run ./...` - **0 issues** (errcheck, staticcheck, unused)
- ✅ Errores siempre envueltos con `%w`
- ✅ `context.Context` como primer parámetro en todo
- ✅ Mocks primero, modelo real después
- ✅ README por PoC en `docs/poc*.md`
- ✅ **Ejercicios de mejora futura** (8 items) documentados en `docs/ejercicios-poc5-mejora-futura.md`

## Mejoras de Seguridad Recientes (Post-PoC 6)

- **Fetch tool endurecida**: Protección SSRF completa - bloquea IPs loopback, privadas, link-local, metadata (169.254.169.254); límite de 3 redirecciones con validación de destino; allow/block lists de dominios por host:port
- **Path resolution segura**: Nuevo `fsutils.resolveWithinBase()` para `write_file` y `csv_file` - resuelve symlinks en componentes intermedios del padre, valida extensiones permitidas, escritura atómica (tmp + rename)
- **read_file no bloqueante**: Usa `O_NONBLOCK` para evitar bloqueos en FIFOs/sockets
- **Variables estandarizadas**: `LLM_*` prefix compartido entre `agentd` y `openrouter-demo` (legacy `OPENROUTER_*` sigue funcionando)
- **MCP client robusto**: Drenaje de stderr, buffers 4MB, close idempotente
- **Streaming tool args**: Acumulación correcta de fragmentos por índice en streaming SSE
- **Subagent runner**: Devuelve causa real del error (no "context canceled")
- **Error handling en tools**: Errores de tools ahora visibles para el modelo con prefijo "error: 