# PoC 5: Microservicio con streaming (SSE)

## Qué se probó

Se implementó un servidor HTTP que expone el bucle del agente via Server-Sent Events (SSE):
- **Endpoint `/health`**: Health check JSON simple
- **Endpoint `/chat` (POST)**: Recibe mensajes, ejecuta bucle del agente, emite eventos SSE
- **Eventos SSE**: `connected`, `message`, `tool_call`, `tool_result`, `done`, `error`
- **Cancelación por desconexión**: Si el cliente cierra la conexión, el contexto de la request se cancela y el agente se detiene
- **Apagado ordenado**: `signal.NotifyContext` + `Server.Shutdown` con timeout

## Qué se aprendió

1. **SSE con `http.Flusher`**: Para streaming real, se hace type assertion a `http.Flusher` y se llama `Flush()` después de cada evento. Sin esto, el buffer no se envía hasta el final.

2. **Headers SSE críticos**:
   - `Content-Type: text/event-stream`
   - `Cache-Control: no-cache`
   - `Connection: keep-alive`
   - `X-Accel-Buffering: no` (desactiva buffering en nginx/proxy)

3. **Formato SSE**: Cada evento = `event: nombre\ndata: json\n\n` (doble newline final). El parser del cliente espera este formato.

4. **Detección de desconexión**: `r.Context().Done()` se cierra cuando el cliente cierra la conexión. El agente lo respeta en cada iteración y en tools.

5. **Timeouts del servidor**: `ReadTimeout`, `WriteTimeout`, `IdleTimeout` previenen conexiones lentas/atascadas.

6. **Apagado graceful**: `signal.NotifyContext` captura SIGINT, `Server.Shutdown` espera requests activas (con timeout).

7. **Tests con `httptest`**: Simula cliente HTTP real, lee eventos SSE del body, verifica secuencia y contenido.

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
go test -race -v ./internal/server/...

# Tests repetidos
go test -race -count=20 ./internal/server/...

# Linter
golangci-lint run ./internal/server/...

# Demo interactiva (inicia servidor en :8080)
go run ./cmd/sse-demo

# En otra terminal, probar con curl:
curl -N -X POST http://localhost:8080/chat \
  -H 'Content-Type: application/json' \
  -d '{"messages":[{"role":"user","content":"Hola"}]}'

# Health check:
curl http://localhost:8080/health
```

## Estructura de archivos

```
internal/server/
├── sse.go              # SSEServer, AgentService, handlers, eventos
├── mock_provider.go    # StreamingMockProvider, MockToolExecutor para demo/tests
├── sse_test.go         # 8 tests (health, chat simple, con tool, desconexión, max iter, request inválido, tool not found)

cmd/sse-demo/
└── main.go             # Demo completa con logging, graceful shutdown
```