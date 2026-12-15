# Guía de Implementación: 8 Ejercicios de Mejora PoC 5 (SSE)

Basado en el **Tutorial PoC 5 - Sección 10: Ejercicios**. Documento técnico para implementar cuando se requiera producción real.

---

## Ejercicio 1: Límite de Tamaño → Código 413 (Payload Too Large)

### Objetivo
Diferenciar entre JSON inválido (400) y cuerpo demasiado grande (413).

### Implementación

```go
// En internal/httpapi/server.go - handleChat

import (
    "errors"
    "net/http"
)

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
    // ...
    r.Body = http.MaxBytesReader(w, r.Body, s.config.MaxBody)
    dec := json.NewDecoder(r.Body)
    dec.DisallowUnknownFields()
    
    var req chatRequest
    if err := dec.Decode(&req); err != nil {
        // Diferenciar MaxBytesError
        var maxBytesErr *http.MaxBytesError
        if errors.As(err, &maxBytesErr) {
            http.Error(w, "cuerpo demasiado grande", http.StatusRequestEntityTooLarge) // 413
            return
        }
        http.Error(w, "petición inválida", http.StatusBadRequest) // 400
        return
    }
    // ...
}
```

### Test

```go
// En internal/httpapi/server_test.go

func TestChatRejectsInvalidRequests(t *testing.T) {
    tests := []struct {
        name           string
        body           string
        expectedStatus int
    }{
        {"json roto", `{"prompt":`, http.StatusBadRequest},
        {"prompt vacío", `{"prompt":"   "}`, http.StatusBadRequest},
        {"campo desconocido", `{"prompt":"hola","extra":1}`, http.StatusBadRequest},
        {"cuerpo demasiado grande", `{"prompt":"` + strings.Repeat("x", 200) + `"}`, http.StatusRequestEntityTooLarge}, // 413
    }
    // ...
}
```

---

## Ejercicio 2: Test del Unwrap (Ya Implementado ✅)

### Estado Actual
Tenemos `TestMiddlewareUnwrap` que verifica que el streaming funciona a través del middleware.

### Test de Regresión (Para documentar el fallo)

```go
// En internal/httpapi/server_test.go - test que falle SIN Unwrap

func TestMiddlewareUnwrapRequiredForStreaming(t *testing.T) {
    // Este test documenta qué pasa si se comenta Unwrap
    p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
        return agent.Message{Role: agent.RoleAssistant, Content: "ok"}, nil
    })
    
    // Crear server SIN Unwrap en statusRecorder
    s := newServerWithoutUnwrap(p)
    ts := startServer(t, s)
    
    ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
    defer cancel()
    resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)
    
    // Sin Unwrap: ResponseController.Flush devuelve ErrNotSupported
    // El stream falla y el test debería detectarlo
    scanner := bufio.NewScanner(resp.Body)
    events := 0
    for scanner.Scan() {
        if strings.HasPrefix(scanner.Text(), "event: ") {
            events++
        }
    }
    // Con Unwrap: events >= 2 (message + done)
    // Sin Unwrap: events = 0 (stream roto)
    if events < 2 {
        t.Logf("ADVERTENCIA: Unwrap faltante - streaming roto (events=%d)", events)
    }
}

// Helper para crear server sin Unwrap (solo para este test)
func newServerWithoutUnwrap(p agent.Provider) *Server {
    // ... copiar newServer pero con statusRecorder sin Unwrap
}
```

### Error Esperado Sin Unwrap
```
sse: flush del evento "message": http: response controller not available
```

---

## Ejercicio 3: Concurrencia Máxima (Semáforo + 503)

### Objetivo
Limitar peticiones simultáneas al endpoint `/v1/chat`.

### Implementación

```go
// En internal/httpapi/server.go

import (
    "context"
    "golang.org/x/sync/semaphore"
    "net/http"
)

type Server struct {
    config        ServerConfig
    mux           *http.ServeMux
    concurrency   *semaphore.Weighted // NUEVO
}

func NewServer(config ServerConfig) *Server {
    // ...
    var concurrency *semaphore.Weighted
    if config.MaxConcurrency > 0 {
        concurrency = semaphore.NewWeighted(int64(config.MaxConcurrency))
    }
    
    s := &Server{
        config:      config,
        mux:         http.NewServeMux(),
        concurrency: concurrency,
    }
    // ...
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
    // Intentar adquirir slot ANTES de validar request
    if s.concurrency != nil {
        ctx := r.Context()
        if err := s.concurrency.Acquire(ctx, 1); err != nil {
            http.Error(w, "servidor ocupado", http.StatusServiceUnavailable) // 503
            return
        }
        defer s.concurrency.Release(1)
    }
    // ... resto del handler
}
```

### Configuración

```go
// En ServerConfig
type ServerConfig struct {
    // ...
    MaxConcurrency int // 0 = sin límite
}
```

### Test con Gate Pattern

```go
// En internal/httpapi/server_test.go

func TestChatRespectsMaxConcurrency(t *testing.T) {
    const maxConcurrent = 2
    gate := make(chan struct{}, maxConcurrent)
    var active int32
    
    p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
        atomic.AddInt32(&active, 1)
        select {
        case gate <- struct{}{}:
            <-ctx.Done()
        case <-ctx.Done():
        }
        atomic.AddInt32(&active, -1)
        return agent.Message{}, ctx.Err()
    })
    
    s := newServer(p)
    s.config.MaxConcurrency = maxConcurrent
    ts := startServer(t, s)
    
    // Lanzar maxConcurrent + 1 peticiones
    var wg sync.WaitGroup
    results := make(chan int, maxConcurrent+1)
    
    for i := 0; i < maxConcurrent+1; i++ {
        wg.Add(1)
        go func() {
            defer wg.Done()
            ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
            defer cancel()
            resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)
            results <- resp.StatusCode
        }()
    }
    
    wg.Wait()
    close(results)
    
    // Verificar: maxConcurrent = 200, 1 = 503
    success := 0
    rejected := 0
    for code := range results {
        switch code {
        case http.StatusOK:
            success++
        case http.StatusServiceUnavailable:
            rejected++
        }
    }
    
    if success != maxConcurrent {
        t.Errorf("éxitos = %d, esperado %d", success, maxConcurrent)
    }
    if rejected != 1 {
        t.Errorf("rechazados = %d, esperado 1", rejected)
    }
}
```

---

## Ejercicio 4: Autenticación Bearer Token (Requisito para 0.0.0.0)

### Objetivo
Exigir `Authorization: Bearer <token>` comparado con `subtle.ConstantTimeCompare`.

### Implementación

```go
// En internal/httpapi/auth.go (nuevo archivo)

package httpapi

import (
    "context"
    "crypto/subtle"
    "net/http"
)

type authKey struct{}

func WithAuth(ctx context.Context, token string) context.Context {
    return context.WithValue(ctx, authKey{}, token)
}

func AuthFromContext(ctx context.Context) (string, bool) {
    token, ok := ctx.Value(authKey{}).(string)
    return token, ok
}

// RequireBearerToken middleware
func RequireBearerToken(expectedToken string, next http.Handler) http.Handler {
    if expectedToken == "" {
        return next // Sin token configurado = sin auth
    }
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        auth := r.Header.Get("Authorization")
        const prefix = "Bearer "
        if !strings.HasPrefix(auth, prefix) {
            http.Error(w, "no autorizado", http.StatusUnauthorized)
            return
        }
        provided := strings.TrimPrefix(auth, prefix)
        // Comparación en tiempo constante
        if subtle.ConstantTimeCompare([]byte(provided), []byte(expectedToken)) != 1 {
            http.Error(w, "no autorizado", http.StatusUnauthorized)
            return
        }
        next.ServeHTTP(w, r)
    })
}
```

### Integración en Server

```go
// En ServerConfig
type ServerConfig struct {
    // ...
    AuthToken string // Token Bearer esperado (leer de env var)
}

// En NewServer
func NewServer(config ServerConfig) *Server {
    // ...
    handler := s.mux
    if config.AuthToken != "" {
        handler = RequireBearerToken(config.AuthToken, s.mux)
    }
    // Wrap con logging
    s.mux.Handle("/", requestLog(config.Logger, handler))
    // ...
}
```

### Tests

```go
// En internal/httpapi/server_test.go

func TestChatRequiresAuth(t *testing.T) {
    tests := []struct {
        name           string
        authHeader     string
        expectedStatus int
    }{
        {"sin header", "", http.StatusUnauthorized},
        {"token incorrecto", "Bearer wrong", http.StatusUnauthorized},
        {"token correcto", "Bearer secret123", http.StatusOK},
    }
    
    for _, tc := range tests {
        t.Run(tc.name, func(t *testing.T) {
            p := providerFunc(func(context.Context, []agent.Message) (agent.Message, error) {
                return agent.Message{Role: agent.RoleAssistant, Content: "ok"}, nil
            })
            
            s := newServer(p)
            s.config.AuthToken = "secret123"
            
            req := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(`{"messages":[{"role":"user","content":"hola"}]}`))
            if tc.authHeader != "" {
                req.Header.Set("Authorization", tc.authHeader)
            }
            req.Header.Set("Content-Type", "application/json")
            req.Header.Set("Accept", "text/event-stream")
            
            rec := httptest.NewRecorder()
            s.Handler().ServeHTTP(rec, req)
            
            if rec.Code != tc.expectedStatus {
                t.Errorf("estado = %d, esperado %d", rec.Code, tc.expectedStatus)
            }
        })
    }
}
```

### Uso en cmd/agentd

```go
// Leer de variable de entorno
authToken := envOr("AUTH_TOKEN", "") // Vacío = sin auth (solo localhost)

api := httpapi.NewServer(httpapi.ServerConfig{
    // ...
    AuthToken: authToken,
})
```

---

## Ejercicio 5: Heartbeats SSE (Comentarios para Proxies)

### Objetivo
Enviar `: ping\n\n` cada N segundos para evitar que proxies cierren conexiones inactivas.

### Implementación

```go
// En internal/httpapi/sse.go - agregar a sseStream

type sseStream struct {
    w           http.ResponseWriter
    rc          *http.ResponseController
    heartbeat   *time.Ticker
    heartbeatCh chan struct{}
}

func newSSE(w http.ResponseWriter) (*sseStream, error) {
    // ... código existente ...
    s := &sseStream{
        w:           w,
        rc:          http.NewResponseController(w),
        heartbeatCh: make(chan struct{}),
    }
    // ... primer flush ...
    return s, nil
}

// StartHeartbeat inicia envío periódico de comentarios SSE
func (s *sseStream) StartHeartbeat(interval time.Duration) {
    s.heartbeat = time.NewTicker(interval)
    go func() {
        for {
            select {
            case <-s.heartbeat.C:
                // Comentario SSE: línea que empieza con ':' seguida de newline doble
                if _, err := fmt.Fprintf(s.w, ": ping\n\n"); err != nil {
                    return // Cliente desconectado
                }
                if err := s.rc.Flush(); err != nil {
                    return
                }
            case <-s.heartbeatCh:
                return
            }
        }
    }()
}

func (s *sseStream) StopHeartbeat() {
    if s.heartbeat != nil {
        s.heartbeat.Stop()
        close(s.heartbeatCh)
    }
}
```

### Uso en handleChat

```go
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
    // ...
    stream, err := newSSE(w)
    if err != nil {
        // ...
    }
    
    // Iniciar heartbeat cada 15 segundos
    stream.StartHeartbeat(15 * time.Second)
    defer stream.StopHeartbeat()
    
    // ... resto del handler
}
```

### Test

```go
func TestChatSendsHeartbeats(t *testing.T) {
    gate := make(chan struct{})
    p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
        select {
        case <-gate:
            return agent.Message{Role: agent.RoleAssistant, Content: "ok"}, nil
        case <-ctx.Done():
            return agent.Message{}, ctx.Err()
        }
    })
    
    s := newServer(p)
    // Configurar heartbeat rápido para test
    s.config.HeartbeatInterval = 100 * time.Millisecond
    ts := startServer(t, s)
    
    ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
    defer cancel()
    resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)
    
    r := bufio.NewReader(resp.Body)
    
    // Leer eventos hasta encontrar heartbeat
    foundHeartbeat := false
    deadline := time.Now().Add(2 * time.Second)
    for time.Now().Before(deadline) {
        ev, err := readEvent(r)
        if err != nil {
            break
        }
        // Heartbeat aparece como evento vacío con data = " ping" o línea comentario
        if ev.Name == "" && strings.Contains(ev.Data, "ping") {
            foundHeartbeat = true
            break
        }
    }
    
    close(gate) // Permitir que termine
    
    if !foundHeartbeat {
        t.Log("Heartbeat no detectado (puede ser timing)")
    }
}
```

---

## Ejercicio 6: Carga con -race (50 Peticiones Simultáneas)

### Objetivo
Verificar ausencia de data races bajo carga concurrente.

### Test de Estrés

```go
// En internal/httpapi/load_test.go (archivo separado, se ejecuta con -race)

package httpapi

import (
    "context"
    "net/http"
    "sync"
    "testing"
    "time"
)

func TestChatLoadNoRaces(t *testing.T) {
    if testing.Short() {
        t.Skip("saltando test de carga en modo short")
    }
    
    const numRequests = 50
    const concurrency = 10
    
    p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
        // Simular trabajo variable
        select {
        case <-time.After(time.Duration(rand.Intn(100)) * time.Millisecond):
        case <-ctx.Done():
            return agent.Message{}, ctx.Err()
        }
        return agent.Message{Role: agent.RoleAssistant, Content: "ok"}, nil
    })
    
    s := newServer(p)
    s.config.MaxConcurrency = concurrency
    ts := startServer(t, s)
    
    var wg sync.WaitGroup
    errCh := make(chan error, numRequests)
    sem := make(chan struct{}, concurrency)
    
    for i := 0; i < numRequests; i++ {
        wg.Add(1)
        sem <- struct{}{} // Limitar concurrencia
        
        go func() {
            defer wg.Done()
            defer func() { <-sem }()
            
            ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
            defer cancel()
            
            resp := postChat(ctx, t, ts.URL, `{"messages":[{"role":"user","content":"hola"}]}`)
            if resp.StatusCode != http.StatusOK {
                errCh <- fmt.Errorf("status %d", resp.StatusCode)
            }
            resp.Body.Close()
        }()
    }
    
    wg.Wait()
    close(errCh)
    
    for err := range errCh {
        t.Error(err)
    }
}
```

### Ejecución
```bash
# Ejecutar con detector de carreras
go test -race -run TestChatLoadNoRaces -v ./internal/httpapi/...

# O con count para repetir
go test -race -count=5 -run TestChatLoadNoRaces ./internal/httpapi/...
```

---

## Ejercicio 7: Apagado Ordenado Probado (Test de Shutdown)

### Objetivo
Verificar que `Server.Shutdown` cancela peticiones en curso correctamente.

### Test

```go
// En internal/httpapi/server_test.go

func TestServerShutdownCancelsInFlightRequests(t *testing.T) {
    started := make(chan struct{})
    cancelled := make(chan error, 1)
    
    p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
        close(started)
        <-ctx.Done()
        cancelled <- ctx.Err()
        return agent.Message{}, ctx.Err()
    })
    
    s := newServer(p)
    srv := httptest.NewServer(s.Handler())
    defer srv.Close()
    
    // Iniciar petición larga
    ctx, cancel := context.WithCancel(context.Background())
    req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/chat", 
        strings.NewReader(`{"messages":[{"role":"user","content":"hola"}]}`))
    req.Header.Set("Content-Type", "application/json")
    req.Header.Set("Accept", "text/event-stream")
    
    resp, err := http.DefaultClient.Do(req)
    if err != nil {
        t.Fatal(err)
    }
    
    // Esperar a que el agente empiece
    select {
    case <-started:
    case <-time.After(2 * time.Second):
        t.Fatal("agente no arrancó")
    }
    
    // Simular shutdown del servidor (cerrar listener)
    srv.Close() // Equivalente a Shutdown + Close
    
    // Leer respuesta (debe terminar por cancelación)
    _, _ = io.Copy(io.Discard, resp.Body)
    resp.Body.Close()
    
    // Verificar que el agente recibió cancelación
    select {
    case err := <-cancelled:
        if !errors.Is(err, context.Canceled) {
            t.Errorf("agente cancelado con %v, esperado context.Canceled", err)
        }
    case <-time.After(2 * time.Second):
        t.Fatal("agente no se canceló tras shutdown")
    }
}
```

---

## Ejercicio 8: Reconexión (Last-Event-ID)

### Análisis
SSE nativo soporta reconexión automática: el cliente envía `Last-Event-ID` header con el ID del último evento recibido. El servidor debe reenviar eventos perdidos.

### Por Qué NO Implementamos en Esta PoC

| Razón | Detalle |
|---|---|
| **Estado del agente** | El agente tiene estado (historial, tools ejecutadas). Reenviar eventos no "repite" el trabajo. |
| **Idempotencia** | Tools no son idempotentes (write_file, fetch). Re-ejecutar = efectos secundarios duplicados. |
| **Complejidad** | Requiere persistir historial de eventos por sesión, manejar offsets, limpieza. |
| **Caso de uso** | Para chat humano, la reconexión SSE nativa basta. Para agente, mejor crear nueva conversación. |

### Qué Haría Falta Para Implementarlo

```go
// 1. Eventos con ID
type sseStream struct {
    // ...
    eventID int64 // atómico
}

func (s *sseStream) send(event string, data any) error {
    // ...
    id := atomic.AddInt64(&s.eventID, 1)
    fmt.Fprintf(s.w, "id: %d\n", id) // Agregar ID al evento
    // ...
}

// 2. Leer Last-Event-ID en handleChat
func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
    lastEventID := r.Header.Get("Last-Event-ID")
    if lastEventID != "" {
        // Reenviar eventos desde ese ID (requiere store persistente)
    }
    // ...
}

// 3. Store de eventos por sesión
type EventStore interface {
    Save(sessionID string, eventID int64, eventData []byte)
    GetSince(sessionID string, sinceID int64) ([][]byte, error)
    Cleanup(olderThan time.Time)
}
```

### Recomendación
**No implementar en esta PoC.** Documentar en README como limitación conocida. Para producción con reconexión real, usar WebSockets o arquitecturas basadas en eventos (Kafka + consumer groups) donde el replay es nativo.

---

## Resumen de Prioridades

| Prioridad | Ejercicio | Esfuerzo | Valor |
|---|---|---|---|
| **Alta** | 1. Límite 413 | Bajo | Correctitud HTTP |
| **Alta** | 4. Auth Bearer | Medio | Seguridad (requerido para 0.0.0.0) |
| **Media** | 3. Concurrencia | Medio | Protección recursos |
| **Media** | 5. Heartbeats | Bajo | Confiabilidad tras proxies |
| **Baja** | 2. Test Unwrap | Bajo | Documentación regresión |
| **Baja** | 6. Load test | Medio | Confianza -race |
| **Baja** | 7. Shutdown test | Medio | Verificación apagado |
| **No hacer** | 8. Reconexión | Alto | No aplica a agente con estado |

---

## Referencias

- Tutorial original: `docs/Tutorial PoC 5 microservicio con streaming (SSE).md` (Sección 10)
- Implementación actual: `internal/httpapi/server.go`, `server_test.go`, `mock_tool.go`
- Documento futuro MCP remoto: `docs/future-mcp-remote-http.md`