# Guía Futura: Integración de Servidores MCP Remotos (HTTP)

> **Nota**: Este documento es una guía de diseño para implementación futura. **No está implementado actualmente**. El harness usa solo MCP local via stdio.

---

## Contexto Actual

El cliente MCP actual (`internal/mcp/client.go`) está diseñado para servidores **locales** lanzados como procesos hijos via `os/exec` comunicándose por **stdio** (JSON-RPC 2.0 sobre newlines).

Para conectar a servidores MCP remotos expuestos via **HTTP/HTTPS** (ej. `https://api-colombia.com/api/v1/mcp`), se requiere un transporte HTTP alternativo.

---

## Diferencias de Transporte

| Aspecto | Local (stdio) | Remoto (HTTP) |
|---------|---------------|---------------|
| Conexión | `os/exec` + pipes | `http.Client` |
| Autenticación | Ninguna (proceso local) | Bearer token / API Key / mTLS |
| Protocolo | JSON-RPC 2.0 \n-delimited | JSON-RPC 2.0 sobre HTTP POST |
| Streaming | No nativo | SSE (Server-Sent Events) |
| Inicio | Cliente lanza servidor | Servidor ya corriendo |
| Health check | Process alive | HTTP GET /health |

---

## Especificación MCP sobre HTTP

Según [Model Context Protocol Spec](https://modelcontextprotocol.io/specification/2024-11-05/basic/transports#http):

### Endpoints
- **POST** `/mcp` — Requests JSON-RPC (request/response)
- **GET** `/mcp` — Streaming via SSE (notifications, progress)
- **DELETE** `/mcp` — Terminate session (opcional)

### Headers Requeridos
```
Content-Type: application/json
Accept: application/json, text/event-stream
MCP-Protocol-Version: 2024-11-05
Authorization: Bearer <token>  (si requiere auth)
```

### Flujo de Inicialización HTTP
```http
POST /mcp
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "initialize",
  "params": {
    "protocolVersion": "2024-11-05",
    "capabilities": {},
    "clientInfo": {"name": "demo-harness", "version": "0.1.0"}
  }
}

Response:
{
  "jsonrpc": "2.0",
  "id": 1,
  "result": {
    "protocolVersion": "2024-11-05",
    "serverInfo": {"name": "...", "version": "..."},
    "capabilities": {"tools": {"listChanged": false}}
  }
}

POST /mcp
{
  "jsonrpc": "2.0",
  "method": "notifications/initialized"
}
```

---

## Diseño Propuesto: Interfaz Transport

```go
// internal/mcp/transport.go (nuevo archivo)

type Transport interface {
    // SendRequest envía request y espera response (request/response)
    SendRequest(ctx context.Context, req JSONRPCRequest) (*JSONRPCResponse, error)
    
    // SendNotification envía notificación sin esperar response
    SendNotification(ctx context.Context, req JSONRPCRequest) error
    
    // StartStream inicia conexión SSE para notificaciones server->client
    StartStream(ctx context.Context) (<-chan JSONRPCNotification, error)
    
    Close() error
}

// StdioTransport implementa Transport para servidor local (actual)
type StdioTransport struct {
    cmd    *exec.Cmd
    stdin  io.WriteCloser
    stdout *bufio.Scanner
    // ... implementación actual movida aquí
}

// HTTPTransport implementa Transport para servidor remoto
type HTTPTransport struct {
    client     *http.Client
    baseURL    string
    apiKey     string
    sessionID  string
    streamConn *http.Response
    // ...
}

// Client usa Transport (refactor)
type Client struct {
    transport Transport
    // ... resto igual
}
```

---

## Implementación HTTPTransport

```go
func NewHTTPTransport(baseURL, apiKey string) *HTTPTransport {
    return &HTTPTransport{
        client: &http.Client{Timeout: 30 * time.Second},
        baseURL: strings.TrimSuffix(baseURL, "/"),
        apiKey:  apiKey,
    }
}

func (t *HTTPTransport) SendRequest(ctx context.Context, req JSONRPCRequest) (*JSONRPCResponse, error) {
    body, _ := json.Marshal(req)
    httpReq, _ := http.NewRequestWithContext(ctx, "POST", t.baseURL+"/mcp", bytes.NewReader(body))
    
    httpReq.Header.Set("Content-Type", "application/json")
    httpReq.Header.Set("Accept", "application/json")
    httpReq.Header.Set("MCP-Protocol-Version", "2024-11-05")
    if t.apiKey != "" {
        httpReq.Header.Set("Authorization", "Bearer "+t.apiKey)
    }
    if t.sessionID != "" {
        httpReq.Header.Set("MCP-Session-ID", t.sessionID)
    }
    
    resp, err := t.client.Do(httpReq)
    if err != nil {
        return nil, err
    }
    defer resp.Body.Close()
    
    // Capturar session ID si el servidor lo devuelve
    if sid := resp.Header.Get("MCP-Session-ID"); sid != "" {
        t.sessionID = sid
    }
    
    var rpcResp JSONRPCResponse
    json.NewDecoder(resp.Body).Decode(&rpcResp)
    return &rpcResp, nil
}

func (t *HTTPTransport) StartStream(ctx context.Context) (<-chan JSONRPCNotification, error) {
    httpReq, _ := http.NewRequestWithContext(ctx, "GET", t.baseURL+"/mcp", nil)
    httpReq.Header.Set("Accept", "text/event-stream")
    httpReq.Header.Set("MCP-Protocol-Version", "2024-11-05")
    if t.apiKey != "" {
        httpReq.Header.Set("Authorization", "Bearer "+t.apiKey)
    }
    if t.sessionID != "" {
        httpReq.Header.Set("MCP-Session-ID", t.sessionID)
    }
    
    resp, err := t.client.Do(httpReq)
    if err != nil {
        return nil, err
    }
    t.streamConn = resp
    
    ch := make(chan JSONRPCNotification, 10)
    go func() {
        defer close(ch)
        scanner := bufio.NewScanner(resp.Body)
        for scanner.Scan() {
            line := scanner.Bytes()
            if bytes.HasPrefix(line, []byte("data: ")) {
                data := bytes.TrimPrefix(line, []byte("data: "))
                var notif JSONRPCNotification
                json.Unmarshal(data, &notif)
                ch <- notif
            }
        }
    }()
    return ch, nil
}
```

---

## Factory Unificado

```go
// internal/mcp/client.go (modificar)

type ClientConfig struct {
    // Local
    Command string
    Args    []string
    
    // Remoto
    BaseURL string
    APIKey  string
    UseHTTP bool
}

func NewClient(config ClientConfig) (*Client, error) {
    var transport Transport
    
    if config.UseHTTP {
        if config.BaseURL == "" {
            return nil, errors.New("BaseURL required for HTTP transport")
        }
        transport = NewHTTPTransport(config.BaseURL, config.APIKey)
    } else {
        if config.Command == "" {
            return nil, errors.New("Command required for stdio transport")
        }
        transport = NewStdioTransport(config.Command, config.Args...)
    }
    
    return &Client{transport: transport}, nil
}
```

---

## Uso Futuro

```go
// Servidor local (actual)
client, _ := mcp.NewClient(mcp.ClientConfig{
    Command: "./mcp-server",
    Args:    []string{},
})

// Servidor remoto (futuro)
client, _ := mcp.NewClient(mcp.ClientConfig{
    UseHTTP: true,
    BaseURL: "https://api-colombia.com/api/v1/mcp",
    APIKey:  os.Getenv("COLOMBIA_API_KEY"),
})

// El resto del código es idéntico
tools, _ := client.ListTools(ctx)
result, _ := client.CallTool(ctx, "get_departments", map[string]any{})
```

---

## Consideraciones de Seguridad

1. **Validar TLS**: `http.Client` con `TLSClientConfig` para cert verification
2. **Rate limiting**: Respetar headers `Retry-After`, implementar backoff
3. **Timeouts diferenciados**: Request timeout vs Stream idle timeout
4. **Reconexión SSE**: Auto-reconnect con exponential backoff
5. **Session management**: Manejar `MCP-Session-ID` header para stateful servers

---

## Testing

```go
// Test contra servidor real (requiere credenciales)
func TestHTTPTransport_Integration(t *testing.T) {
    apiKey := os.Getenv("COLOMBIA_API_KEY")
    if apiKey == "" {
        t.Skip("COLOMBIA_API_KEY not set")
    }
    
    transport := NewHTTPTransport("https://api-colombia.com/api/v1/mcp", apiKey)
    client := &Client{transport: transport}
    
    if err := client.Start(ctx); err != nil {
        t.Fatal(err)
    }
    
    tools, _ := client.ListTools(ctx)
    // Verificar tools esperadas...
}
```

---

## Checklist de Implementación

- [ ] Crear `transport.go` con interfaz `Transport`
- [ ] Mover lógica stdio actual a `StdioTransport`
- [ ] Implementar `HTTPTransport` con POST + SSE
- [ ] Refactor `Client` para usar `Transport`
- [ ] Añadir `ClientConfig` y factory `NewClient`
- [ ] Tests unitarios para ambos transports
- [ ] Test de integración contra servidor real
- [ ] Documentar variables de entorno necesarias
- [ ] Actualizar demos para mostrar ambos modos

---

## Referencias

- [MCP Spec - Transports](https://modelcontextprotocol.io/specification/2024-11-05/basic/transports)
- [MCP Spec - HTTP Transport](https://modelcontextprotocol.io/specification/2024-11-05/basic/transports#http)
- [JSON-RPC 2.0 Spec](https://www.jsonrpc.org/specification)
- [SSE Spec](https://html.spec.whatwg.org/multipage/server-sent-events.html)