# PoC 5: Microservicio con streaming (SSE) - httpapi

## Qué se probó

Se implementó un servidor HTTP (paquete `httpapi`) que expone el bucle del agente via Server-Sent Events (SSE), alineado con los lineamientos del tutorial:
- **Endpoint `GET /health`**: Health check JSON simple (`{"status":"ok"}`)
- **Endpoint `POST /v1/chat`**: Recibe mensajes, ejecuta bucle del agente, emite eventos SSE incrementales
- **Eventos SSE**: `message` (assistant/tool), `tool_call`, `done`, `error`
- **DTOs públicos separados** de tipos de dominio (`chatRequest`, `messageEvent`, `toolCallEvent`, `errorEvent`, `doneEvent`)
- **Validación de request**: `MaxBody`, `DisallowUnknownFields`, `Accept: text/event-stream`
- **Error code mapping**: Sin filtrar detalles internos (`timeout`, `canceled`, `max_iterations`, `internal`)
- **Middleware de logging** con `Unwrap()` para que `http.ResponseController` funcione
- **Cancelación por desconexión**: `r.Context().Done()` cancela el agente
- **Apagado ordenado**: `signal.NotifyContext` + `Server.Shutdown` con timeout
- **Write deadline por evento**: `ResponseController.SetWriteDeadline` (no `WriteTimeout` global)

## Qué se aprendió (alineado con tutorial)

1. **ResponseController es esencial**: `SetWriteDeadline` por evento, `Flush()` después de cada write. `WriteTimeout` global no permite deadlines individuales.

2. **Middleware necesita `Unwrap()`**: Sin `Unwrap()`, `http.ResponseController` ve el wrapper, no el `ResponseWriter` real → `Flush()` falla silenciosamente.

3. **DTOs separados**: Mantiene API estable, evita filtrar campos internos, permite versionado.

4. **Error code mapping**: Mapea errores internos a códigos públicos (`timeout`, `canceled`, `internal`) - nunca filtrar detalles.

5. **Validación temprana**: Body limit, unknown fields, content-type, Accept header antes de abrir stream.

6. **Tests determinísticos con gate pattern**: Canales para sincronizar producer/consumer en tests de streaming.

7. **Tests de seguridad**: Rechaza JSON inválido, mensajes vacíos, campos desconocidos, body demasiado grande.

## Qué quedó pendiente

- [ ] Autenticación/autorización en endpoints
- [ ] Rate limiting
- [ ] Métricas (Prometheus/OpenTelemetry)
- [ ] Streaming de tokens del modelo (no solo eventos de tools)
- [ ] Reconnection/resume (Last-Event-ID header)
- [ ] Compresión (gzip) para eventos grandes

## Cómo ejecutarlo

```bash
# Tests con detector de carreras
go test -race -v ./internal/httpapi/...

# Tests repetidos
go test -race -count=20 ./internal/httpapi/...

# Linter
golangci-lint run ./internal/httpapi/...

# Demo interactiva (inicia servidor en :8080)
go run ./cmd/sse-demo

# En otra terminal, probar con curl:
curl -N -X POST http://localhost:8080/v1/chat \
  -H 'Content-Type: application/json' \
  -H 'Accept: text/event-stream' \
  -d '{"messages":[{"role":"user","content":"Hola"}]}'

# Health check:
curl http://localhost:8080/health
```

## Estructura de archivos

```
internal/httpapi/
├── server.go           # Server, AgentRunner, SSE stream, middleware, error codes, DTOs
├── mock_tool.go        # MockToolExecutor para demo/tests
├── server_test.go      # 7 tests (streaming incremental, cancelación, error no filtra, validación request, health, middleware Unwrap)

cmd/sse-demo/
└── main.go             # Demo completa con httpapi

cmd/agentd/
└── main.go             # Servidor producción con tools reales (read_file, write_file, fetch)
```