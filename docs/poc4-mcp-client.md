# PoC 4: Cliente MCP

## Qué se probó

Se implementó un cliente y servidor MCP (Model Context Protocol) básicos:
- **Cliente**: Lanza servidor como proceso hijo, comunicándose por stdin/stdout (JSON-RPC 2.0)
- **Servidor**: Registra tools y maneja requests: `initialize`, `tools/list`, `tools/call`
- **Ciclo de vida**: Inicio → Initialize → Initialized notification → List/Call tools → Shutdown limpio
- **Manejo de errores**: Tool no encontrada, tool falla, cancelación por contexto, timeouts
- **Tests de integración**: Cliente real contra servidor real compilado como binario

## Qué se aprendió

1. **JSON-RPC 2.0 sobre stdio**: El protocolo MCP usa JSON-RPC 2.0 con `Content-Length` headers o newlines. Implementación simple usa newlines.

2. **`os/exec` para procesos hijos**: `StdinPipe`, `StdoutPipe`, `StderrPipe` para comunicación bidireccional. Importante: cerrar pipes y `Wait()` para evitar procesos huérfanos.

3. **`bufio.Scanner` para lectura línea a línea**: Cada respuesta JSON-RPC llega en una línea. Goroutine dedicada (`readLoop`) despacha respuestas a canales por request ID.

4. **Inicialización en dos pasos**: `initialize` request + `notifications/initialized` notification. El servidor debe responder capabilities en initialize.

5. **Cancelación propagada**: El contexto se pasa a handlers de tools. El cliente respeta timeout/cancelación en `sendRequest` con `select` sobre canal de respuesta y `ctx.Done()`.

6. **Tests de integración reales**: Compilar servidor de prueba como binario (`go build -o ...`) y lanzarlo desde el test. Verifica flujo completo sin mocks.

## Qué quedó pendiente

- [ ] Soporte para `resources/` y `prompts/` capabilities
- [ ] Reconexión automática si el servidor muere
- [ ] Autenticación/autorización (MCP no la define, pero se puede añadir)
- [ ] Cliente basado en SDK oficial de Go (modelcontextprotocol/go-sdk) cuando madure
- [ ] Streaming de resultados de tools grandes
- [ ] Validación de schema de entrada de tools

## Cómo ejecutarlo

```bash
# Tests con detector de carreras
go test -race -v ./internal/mcp/...

# Tests repetidos
go test -race -count=10 ./internal/mcp/...

# Linter
golangci-lint run ./internal/mcp/...

# Demo interactiva (compila servidor, conecta, lista tools, llama echo y fail)
go run ./cmd/mcp-demo
```

## Estructura de archivos

```
internal/mcp/
├── client.go        # Cliente MCP (lanza servidor, JSON-RPC, init, list, call)
├── server.go        # Servidor MCP simple (registro tools, handlers)
├── client_test.go   # 5 tests de integración (éxito, error tool, not found, timeout, no init)
├── testserver/
│   └── main.go      # Servidor de prueba con tools: echo, fail, slow
└── cmd/mcp-demo/
    └── main.go      # Demo completa
```