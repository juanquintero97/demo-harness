# PoC 6: Integración con modelo real (OpenRouter)

## Qué se probó

Se implementó un proveedor real `OpenRouterProvider` que:
- Implementa la interfaz `agent.Provider` (compatibilidad total con PoC 1)
- Usa la API de OpenRouter (compatible con OpenAI) con modelo `openrouter/free` (Free Model Router)
- Soporta **tools/function calling** pasando definiciones JSON Schema al modelo
- Soporta **streaming** (SSE) para PoC 5
- Configuración 100% por variables de entorno (API key, base URL, modelo)
- Manejo de errores HTTP y API con mensajes descriptivos
- Timeouts y reintentos configurables via `http.Client`

## Qué se aprendió

1. **Interfaz `Provider` funciona sin cambios**: El bucle del agente (`AgentLoop`) no necesitó **ninguna modificación** para usar el proveedor real. Solo se cambió la implementación de la interfaz. Esto valida el diseño por interfaces de la PoC 1.

2. **Function Calling en OpenRouter**: Se pasan las tools en el campo `tools` del request con `tool_choice: "auto"`. El modelo decide cuándo usarlas y devuelve `tool_calls` en la respuesta.

3. **Variables de entorno para secretos**: La API key se lee de `OPENROUTER_API_KEY` (nunca en código ni repo). El `.gitignore` ya protege contra commits accidentales.

4. **Streaming SSE parsing**: OpenRouter devuelve Server-Sent Events con formato `data: {json}\n\n`. Implementamos un `sseScanner` que parsea chunks incrementales y emite deltas de contenido y tool calls.

5. **Modelo `openrouter/free`**: El Free Model Router rota entre modelos gratuitos. Funciona bien para tools y conversación general. Para producción se fijaría un modelo específico (ej. `meta-llama/llama-3.1-8b-instruct:free`).

6. **Test de integración real**: `TestOpenRouterProvider_Integration` salta si no hay API key, permitiendo CI/CD sin credenciales.

## Qué quedó pendiente

- [ ] Proveedor para **Ollama** (modelos locales)
- [ ] Rate limiting y backoff automático (429 handling)
- [ ] Métricas de tokens/latencia (OpenTelemetry)
- [ ] Soporte para `tool_choice: "required"` para forzar uso de tools
- [ ] Validación de schema de entrada de tools antes de enviar
- [ ] Cache de respuestas (semantic caching via OpenRouter headers)

## Cómo ejecutarlo

```bash
# Exportar API key (solo en sesión, no en repo)
export OPENROUTER_API_KEY=sk-or-v1-...

# Test de integración (requiere API key)
go test -race -v ./internal/provider/... -run Integration

# Demo completa con tools
go run ./cmd/openrouter-demo

# Demo con modelo específico
OPENROUTER_MODEL=meta-llama/llama-3.1-8b-instruct:free go run ./cmd/openrouter-demo
```

## Variables de entorno

| Variable | Descripción | Default |
|----------|-------------|---------|
| `OPENROUTER_API_KEY` | **Requerida** - Tu API key de OpenRouter | - |
| `OPENROUTER_BASE_URL` | Base URL de la API | `https://openrouter.ai/api/v1` |
| `OPENROUTER_MODEL` | Modelo a usar | `openrouter/free` |

## Arquitectura final

```
┌─────────────────────────────────────────────────────────────┐
│                      AgentLoop (PoC 1)                       │
│  - Max iterations, context cancellation, error wrapping     │
└──────────────────────────┬──────────────────────────────────┘
                           │ interface Provider
           ┌───────────────┴───────────────┐
           ▼                               ▼
    ┌──────────────┐                ┌──────────────┐
    │ MockProvider │                │OpenRouterProv│
    │  (PoC 1-5)   │                │   (PoC 6)    │
    │ Pre-programed│                │ HTTP + Tools │
    │ responses    │                │ Streaming    │
    └──────────────┘                └──────────────┘
```

## Validación PoC 6 completada ✅

- ✅ Bucle del agente funciona con modelo real sin cambios
- ✅ Tools funcionan: `read_file` ejecutado correctamente
- ✅ Streaming implementado (para SSE en PoC 5)
- ✅ API key solo en env var, nunca en código/repo
- ✅ Tests pasan con y sin API key (skip si no hay)