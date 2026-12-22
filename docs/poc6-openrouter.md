# PoC 6: Integración con modelo real (OpenAI-compatible / OpenRouter)

## Qué se probó

Se implementó un proveedor `openaicompat.Provider` genérico compatible con cualquier API OpenAI-compatible (OpenRouter, LiteLLM proxy, etc.) que:
- Implementa la interfaz `agent.Provider` (compatibilidad total con PoC 1)
- Soporta **tools/function calling** pasando definiciones JSON Schema al modelo
- Soporta **streaming** (SSE) para PoC 5 via `CompleteStream`
- Configuración 100% por variables de entorno (`LLM_BASE_URL`, `LLM_API_KEY`, `LLM_MODEL`)
- **Tipo `Secret` seguro**: API key nunca aparece en logs, JSON, errores, ni `fmt` output
- **Reintentos robustos**: backoff exponencial + jitter + respeto a `Retry-After`, solo en 429/5xx/errores de red
- **Lectura acotada**: `LimitReader` 4MiB respuesta, 512B error body
- **Selector `PROVIDER`**: alterna entre `scripted` (mock) y `openai` (real) sin cambiar código
- **Tests unitarios completos** con `httptest` (protocolo, reintentos, cancelación, key leak) - no requieren API key

## Qué se aprendió

1. **Interfaz `Provider` funciona sin cambios**: El bucle del agente (`AgentLoop`) no necesitó **ninguna modificación** para usar el proveedor real. Solo se cambió la implementación de la interfaz. Esto valida el diseño por interfaces de la PoC 1.

2. **Function Calling en API OpenAI-compatible**: Se pasan las tools en el campo `tools` del request con `tool_choice: "auto"`. El modelo decide cuándo usarlas y devuelve `tool_calls` en la respuesta. Los argumentos viajan como **string JSON** (no objeto).

3. **Tipo `Secret` para proteger la API key**: Implementa `fmt.Stringer`, `slog.LogValuer`, `encoding.TextMarshaler`, `json.Marshaler` para redactar automáticamente en todas las vías de salida (logs, JSON, fmt, errores).

4. **Reintentos selectivos**: Solo se reintentan errores que pueden resolverse solos (429, 5xx, fallos de red). Un 400/401/403 no cambiará por insistir. Se verifica `ctx.Err()` **antes** de decidir reintentar para no reintentar peticiones canceladas.

5. **Backoff exponencial con jitter**: Base configurable (default 500ms), duplica cada intento (hasta 64x), añade jitter 25%, respeta `Retry-After` del servidor (con tope 1 min).

6. **Streaming tool calls incrementales**: Los chunks del stream pueden traer tool calls parciales por `index`. Se acumulan y combinan hasta `finish_reason`.

7. **Tests con servidor falso (`httptest`)**: Cubren protocolo, serialización de historial, reintentos (429→200, 400 no reintenta, max retries), cancelación por contexto, y verificación de que la key nunca filtra en 4 salidas (error, fmt, JSON, slog JSON).

8. **Wire types separados**: Tipos de protocolo (`wireMessage`, `wireTool`, `chatRequest`, `chatResponse`) viven en `wire.go` interno, no se exportan. El resto del programa solo conoce `agent.Message` y `ToolSpec`.

## Variables de entorno

### Para `agentd` (servidor producción) - usa prefijo `LLM_`

| Variable | Descripción | Default |
|----------|-------------|---------|
| `PROVIDER` | `scripted` (mock) o `openai` (real) | `scripted` |
| `LLM_BASE_URL` | Base URL API (OpenRouter, LiteLLM, etc.) | Requerido para `openai` |
| `LLM_API_KEY` | **Requerida para `openai`** - API key | - |
| `LLM_MODEL` | Modelo a usar | Requerido para `openai` |

### Para `openrouter-demo` (demo interactiva) - usa prefijo estandarizado `LLM_*` (compartido con `agentd`)

| Variable | Descripción | Default |
|----------|-------------|---------|
| `LLM_API_KEY` | **Requerida** - API key (OpenRouter, etc.) | - |
| `LLM_BASE_URL` | Base URL | `https://openrouter.ai/api/v1` |
| `LLM_MODEL` | Modelo | `openrouter/free` |

> **Compatibilidad legacy**: `OPENROUTER_API_KEY`, `OPENROUTER_BASE_URL`, `OPENROUTER_MODEL` siguen funcionando (override de `LLM_*`).

## Arquitectura

```
┌─────────────────────────────────────────────────────────────┐
│                      AgentLoop (PoC 1)                       │
│  - Max iterations, context cancellation, error wrapping     │
└──────────────────────────┬──────────────────────────────────┘
                           │ interface Provider
           ┌───────────────┴───────────────┐
           ▼                               ▼
    ┌──────────────┐                ┌──────────────────┐
    │ MockProvider │                │openaicompat.Prov │
    │  (PoC 1-5)   │                │   (PoC 6)        │
    │ Pre-programed│                │ HTTP + Tools     │
    │ responses    │                │ Streaming        │
    └──────────────┘                │ Retries + Secret │
                                   └──────────────────┘
```

## Tools disponibles

El proveedor recibe las definiciones de estas tools registradas en `internal/tools/`:

| Tool | Extensiones | Descripción |
|------|-------------|-------------|
| `read_file` | `.txt`, `.md`, `.markdown` | Lectura segura con límites de tamaño |
| `write_file` | `.txt`, `.md`, `.markdown` | Escritura segura, overwrite configurable |
| `csv_file` | `.csv` | **Nueva** - Lectura/escritura CSV con delimitador configurable, headers, límites de filas |
| `fetch` | N/A | HTTP/HTTPS a APIs públicas con allow/block list, timeouts |

## Cómo ejecutarlo

### Servidor producción (`agentd`)

```bash
# .env se carga AUTOMÁTICAMENTE desde la raíz del proyecto

# Opción 1: Mock provider (sin API key, para testing)
PROVIDER=scripted go run ./cmd/agentd

# Opción 2: Proveedor real (OpenRouter, LiteLLM, etc.) - .env carga automático
cp .env.example .env
# Edita .env con LLM_BASE_URL, LLM_API_KEY, LLM_MODEL
PROVIDER=openai go run ./cmd/agentd

# Probar con curl
curl -N -X POST http://127.0.0.1:8080/v1/chat \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -d '{"messages":[{"role":"user","content":"Lee notas.txt y resume"}]}'
```

### Demo interactiva (`openrouter-demo`)

```bash
# .env se carga AUTOMÁTICAMENTE desde la raíz del proyecto

# Opción 1: Archivo .env (recomendado - carga automática)
cp .env.example .env
# Edita .env con tu LLM_API_KEY, LLM_BASE_URL, LLM_MODEL
go run ./cmd/openrouter-demo

# Opción 2: Variables de entorno (override .env) - estandarizadas LLM_*
export LLM_API_KEY=sk-or-v1-...
export LLM_BASE_URL=https://openrouter.ai/api/v1
export LLM_MODEL=openrouter/free
go run ./cmd/openrouter-demo

# Compatibilidad hacia atrás (legacy): OPENROUTER_* también funciona
export OPENROUTER_API_KEY=sk-or-v1-...
go run ./cmd/openrouter-demo
```

## Tests

```bash
# Tests unitarios (no requieren API key - usan httptest)
go test -race -v ./internal/provider/openaicompat/...

# Todos los tests con race detector
go test -race -count=20 ./internal/provider/openaicompat/...
```

## Validación PoC 6 completada ✅

- ✅ Bucle del agente funciona con modelo real sin cambios
- ✅ Tools funcionan: `read_file`, `write_file`, `fetch` ejecutadas correctamente
- ✅ Streaming implementado (para SSE en PoC 5)
- ✅ API key protegida con tipo `Secret` (nunca en logs/JSON/errores)
- ✅ Reintentos robustos con backoff + jitter + Retry-After
- ✅ Tests unitarios completos con `httptest` (12 tests)
- ✅ Selector `PROVIDER` alterna mock/real sin cambiar código
- ✅ Compatible con OpenRouter, LiteLLM proxy, o cualquier OpenAI-compatible