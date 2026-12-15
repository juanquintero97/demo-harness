# Tutorial PoC 5: microservicio con streaming (SSE)

Preparado el 15 de diciembre de 2026, como parte de la guía de pruebas de concepto del arnés de agente en Go. Se apoya en el bucle de la PoC 1 y es independiente de las PoC 3 y 4.

## 1. Qué vamos a construir

Un servicio HTTP que expone el agente. Un cliente envía un prompt y recibe, en tiempo real, cada mensaje que el agente añade al historial (respuestas del asistente, llamadas a tools y sus resultados) mediante Server-Sent Events (SSE). El servicio debe:

- emitir los eventos a medida que ocurren, sin esperar al final;
- cancelar el trabajo del agente si el cliente se desconecta;
- registrar logs estructurados con un identificador por petición;
- apagarse de forma ordenada;
- no filtrar errores internos al cliente.

Tiempo orientativo: 1 a 2 días. Rama `feat/poc-http-sse`. Esta PoC usa el proveedor falso, así que no necesita API key.

```
internal/agent/agent.go          (cambio pequeño: observador de mensajes)
internal/httpapi/server.go
internal/httpapi/sse.go
internal/httpapi/middleware.go
internal/httpapi/server_test.go
cmd/agentd/main.go
```

## 2. Paso 1: SSE en cinco ideas

1. SSE es una respuesta HTTP normal que **no termina**: el servidor mantiene la conexión abierta y va escribiendo eventos.
2. La respuesta lleva `Content-Type: text/event-stream`.
3. Cada evento es texto: una línea `event: <nombre>`, una línea `data: <contenido>` y una línea en blanco que lo cierra.
4. Entre escrituras hay que hacer **flush**; si no, el servidor o un proxy acumula los datos en un búfer y el cliente no ve nada hasta el final.
5. Si el cliente cierra la conexión, el contexto de la petición se cancela. Es la señal para dejar de trabajar.

**A estudiar:** la guía de SSE de MDN ("Using server-sent events"), la documentación de `net/http` (`Server`, `ServeMux`, `ResponseController`) y los patrones de `ServeMux` con método y ruta que trae Go desde la versión 1.22 (por ejemplo `"POST /v1/chat"`).

## 3. Paso 2: Hacer observable el bucle (`internal/agent/agent.go`)

Hoy `Run` devuelve el historial al final. Para hacer streaming, el servicio necesita enterarse de cada mensaje cuando se añade. La forma más simple es un observador.

Añade al struct `Agent` un campo y dos métodos:

```go
type Agent struct {
	// ...los campos que ya tienes...
	onMessage func(Message)
}

// OnMessage registra una función que recibe cada mensaje que Run añade al historial.
// Debe configurarse antes de llamar a Run; no es segura para uso concurrente.
func (a *Agent) OnMessage(fn func(Message)) { a.onMessage = fn }

func (a *Agent) emit(m Message) {
	if a.onMessage != nil {
		a.onMessage(m)
	}
}
```

Y en `Run`, llama a `a.emit(...)` justo después de cada `append` al historial: tanto la respuesta del asistente como cada resultado de tool. Adapta los nombres a tu código.

Su test, en `agent_test.go`:

```go
func TestRunEmitsMessagesInOrder(t *testing.T) {
	p := NewScriptedProvider(
		Message{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c1", "eco")}},
		Message{Role: RoleAssistant, Content: "listo"},
	)
	a := New(p, NewToolRegistry(EchoTool{}), 5)
	var got []Role
	a.OnMessage(func(m Message) { got = append(got, m.Role) })

	if _, err := a.Run(context.Background(), []Message{{Role: RoleUser, Content: "hola"}}); err != nil {
		t.Fatal(err)
	}

	want := []Role{RoleAssistant, RoleTool, RoleAssistant}
	if !slices.Equal(got, want) {
		t.Errorf("mensajes emitidos = %v, esperado %v", got, want)
	}
}
```

**Por qué así**

- Un callback es la opción más simple y no cambia la firma de `Run`, así que el código y los tests de las PoC anteriores siguen funcionando.
- El observador **no es seguro para uso concurrente** porque `onMessage` es un campo normal. Por eso el servicio creará **un agente nuevo por petición**, igual que el orquestador de la PoC 3 crea uno por tarea.
- Solo se emiten los mensajes que se añaden, no el historial inicial: el cliente ya conoce su propio prompt.

**A estudiar:** funciones como valores (first-class functions) y el patrón observador en Go.

## 4. Paso 3: El servidor HTTP (`internal/httpapi/server.go`)

```go
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"sandbox/internal/agent"
)

// NewAgentFunc construye un agente para una petición y lo conecta al observador.
type NewAgentFunc func(onMessage func(agent.Message)) *agent.Agent

type Server struct {
	newAgent       NewAgentFunc
	logger         *slog.Logger
	maxBody        int64
	requestTimeout time.Duration
}

func New(newAgent NewAgentFunc, logger *slog.Logger) *Server {
	return &Server{
		newAgent:       newAgent,
		logger:         logger,
		maxBody:        1 << 20, // 1 MiB
		requestTimeout: 2 * time.Minute,
	}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("POST /v1/chat", s.handleChat)
	return requestLog(s.logger, mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if _, err := w.Write([]byte("ok")); err != nil {
		s.logger.Debug("healthz: escribir respuesta", "error", err)
	}
}

// Tipos de la interfaz pública: separados del dominio a propósito.
type chatRequest struct {
	Prompt string `json:"prompt"`
}

type messageEvent struct {
	Role       string   `json:"role"`
	Content    string   `json:"content,omitempty"`
	ToolCalls  []string `json:"tool_calls,omitempty"` // solo los nombres
	ToolCallID string   `json:"tool_call_id,omitempty"`
}

type errorEvent struct {
	Code string `json:"code"`
}

type doneEvent struct{}

func toEvent(m agent.Message) messageEvent {
	ev := messageEvent{Role: string(m.Role), Content: m.Content, ToolCallID: m.ToolCallID}
	for _, tc := range m.ToolCalls {
		ev.ToolCalls = append(ev.ToolCalls, tc.Name)
	}
	return ev
}

// errorCode traduce errores internos a códigos estables, sin filtrar detalles.
func errorCode(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	case errors.Is(err, agent.ErrMaxIterations):
		return "max_iterations"
	default:
		return "internal"
	}
}

func (s *Server) handleChat(w http.ResponseWriter, r *http.Request) {
	logger := loggerFrom(r.Context(), s.logger)

	r.Body = http.MaxBytesReader(w, r.Body, s.maxBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var req chatRequest
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "petición inválida", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Prompt) == "" {
		http.Error(w, "el campo prompt es obligatorio", http.StatusBadRequest)
		return
	}

	stream, err := newSSE(w)
	if err != nil {
		logger.Error("streaming no soportado", "error", err)
		http.Error(w, "error interno", http.StatusInternalServerError)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.requestTimeout)
	defer cancel()

	a := s.newAgent(func(m agent.Message) {
		if err := stream.send("message", toEvent(m)); err != nil {
			// Escribir falló: el cliente se fue. Dejamos de trabajar para él.
			logger.Warn("no se pudo escribir al cliente; cancelando", "error", err)
			cancel()
		}
	})

	if _, err := a.Run(ctx, []agent.Message{{Role: agent.RoleUser, Content: req.Prompt}}); err != nil {
		logger.Error("el agente terminó con error", "error", err)
		if serr := stream.send("error", errorEvent{Code: errorCode(err)}); serr != nil {
			logger.Debug("no se pudo enviar el evento de error", "error", serr)
		}
		return
	}
	if err := stream.send("done", doneEvent{}); err != nil {
		logger.Debug("no se pudo enviar el evento final", "error", err)
	}
}
```

**Por qué así**

- **`NewAgentFunc` en lugar de un `*agent.Agent`:** el servicio crea un agente por petición, porque el observador de cada uno apunta a una conexión distinta.
- **DTO propios (`messageEvent`):** los tipos del dominio (`agent.Message`) no llevan tags JSON y no deberían filtrarse tal cual al exterior. Si mañana cambian, la API pública no se rompe. Aquí solo se envían los nombres de las tools, no sus argumentos.
- **`http.MaxBytesReader` y `DisallowUnknownFields`:** limitan el tamaño del cuerpo y rechazan campos desconocidos. Son las defensas básicas de un endpoint que recibe JSON de un tercero.
- **Validar antes de abrir el stream:** una vez que escribes la cabecera 200 ya no puedes devolver un 400. Los errores de entrada se resuelven antes de `newSSE`.
- **`errorCode`:** el cliente recibe un código estable y el detalle va al log. Un mensaje interno puede contener rutas, claves o texto del modelo que no debe salir.
- **`cancel()` cuando falla una escritura:** es lo que convierte una desconexión en el fin del trabajo del agente. Sin esto, el agente seguiría consumiendo recursos para nadie.
- **Todos los errores de escritura se registran:** ninguno se descarta con `_`, siguiendo la regla del plan del equipo.
- **`context.WithTimeout` por petición:** ninguna petición puede mantener un agente vivo sin límite.

**A estudiar:** `http.ServeMux` con patrones, `json.Decoder` (`DisallowUnknownFields`), `errors.Is` con `switch` sin expresión, y `context.WithTimeout`.

## 5. Paso 4: El flujo SSE (`internal/httpapi/sse.go`)

```go
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

const writeTimeout = 10 * time.Second

type sseStream struct {
	w  http.ResponseWriter
	rc *http.ResponseController
}

// newSSE prepara la respuesta como flujo de eventos y envía ya las cabeceras.
func newSSE(w http.ResponseWriter) (*sseStream, error) {
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no") // evita el búfer de proxies tipo nginx

	s := &sseStream{w: w, rc: http.NewResponseController(w)}
	if err := s.rc.Flush(); err != nil {
		return nil, fmt.Errorf("sse: la respuesta no admite flush: %w", err)
	}
	return s, nil
}

// send escribe un evento y lo vacía al cliente.
func (s *sseStream) send(event string, data any) error {
	payload, err := json.Marshal(data)
	if err != nil {
		return fmt.Errorf("sse: codificar evento %q: %w", event, err)
	}
	// Un plazo por escritura: un cliente lento no puede bloquearnos para siempre.
	if err := s.rc.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return fmt.Errorf("sse: fijar plazo de escritura: %w", err)
	}
	if _, err := fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", event, payload); err != nil {
		return fmt.Errorf("sse: escribir evento %q: %w", event, err)
	}
	if err := s.rc.Flush(); err != nil {
		return fmt.Errorf("sse: flush del evento %q: %w", event, err)
	}
	return nil
}
```

**Por qué así**

- **`http.ResponseController`** (desde Go 1.20) es la forma moderna de hacer flush y fijar plazos de escritura. Reemplaza la aserción de tipo a `http.Flusher` y funciona a través de envoltorios que implementen `Unwrap` (ver el middleware).
- **El primer `Flush` envía las cabeceras.** Si el `ResponseWriter` no admite flush, el error llega antes de haber escrito nada y el handler todavía puede responder con un 500.
- **El plazo de escritura por evento** reemplaza a un `WriteTimeout` global del servidor, que cortaría cualquier stream largo.
- **`json.Marshal` produce una sola línea**, lo que encaja con una única línea `data:`. Si alguna vez enviaras texto con saltos de línea, SSE exige una línea `data:` por cada línea de texto.
- **`\n\n` al final de cada evento** es lo que le indica al cliente que el evento terminó.

**A estudiar:** `http.ResponseController`, `http.ErrNotSupported` y el formato de SSE en MDN.

## 6. Paso 5: Middleware de logs (`internal/httpapi/middleware.go`)

```go
package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"time"
)

type ctxKey struct{}

func loggerFrom(ctx context.Context, fallback *slog.Logger) *slog.Logger {
	if l, ok := ctx.Value(ctxKey{}).(*slog.Logger); ok {
		return l
	}
	return fallback
}

func newRequestID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// statusRecorder recuerda el código de estado para poder registrarlo.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Unwrap permite que http.ResponseController llegue al ResponseWriter original.
// Sin este método el streaming se rompe en silencio.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func requestLog(base *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		logger := base.With("request_id", newRequestID(), "method", r.Method, "path", r.URL.Path)
		ctx := context.WithValue(r.Context(), ctxKey{}, logger)

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r.WithContext(ctx))

		logger.Info("petición completada",
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds())
	})
}
```

**Por qué así**

- **`Unwrap` es imprescindible.** Un envoltorio de `ResponseWriter` oculta las interfaces opcionales del original (como la de hacer flush). Sin `Unwrap`, `ResponseController.Flush` devuelve `ErrNotSupported` y el streaming falla. Es un error clásico en middleware de Go. El test de streaming del Paso 7 pasa por este middleware, así que lo protege.
- **`context.WithValue` solo para datos del ámbito de la petición** (aquí, el logger con su identificador). No se usa para pasar parámetros opcionales de funciones. La clave es un tipo propio no exportado para que ningún otro paquete pueda colisionar con ella.
- **`slog.With`** crea un logger con atributos fijos; el identificador de petición aparece en todas las líneas de esa petición y permite correlacionarlas.
- **No se registra el prompt ni el cuerpo:** pueden contener datos sensibles. Registra metadatos (método, ruta, estado, duración).

**A estudiar:** `log/slog` (documentación del paquete y el artículo del Blog de Go "Structured Logging with slog"), las buenas prácticas de `context.WithValue` y la incrustación de interfaces en structs.

## 7. Paso 6: El servicio (`cmd/agentd/main.go`)

```go
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"sandbox/internal/agent"
	"sandbox/internal/httpapi"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "agentd:", err)
		os.Exit(1)
	}
}

func run() error {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	sigCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// baseCtx es el padre de todas las peticiones; se cancela si el apagado se alarga.
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	api := httpapi.New(newDemoAgent, logger)
	srv := &http.Server{
		Addr:              envOr("ADDR", "127.0.0.1:8080"),
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return baseCtx },
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("escuchando", "addr", srv.Addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		return err
	case <-sigCtx.Done():
	}

	logger.Info("apagando")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		cancelBase() // cancela las peticiones que sigan en curso
		if cerr := srv.Close(); cerr != nil {
			logger.Error("cerrar el servidor", "error", cerr)
		}
		return fmt.Errorf("apagado forzado: %w", err)
	}
	return nil
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// slowProvider añade una pausa antes de cada respuesta para que el streaming se vea en la terminal.
type slowProvider struct {
	inner agent.Provider
	delay time.Duration
}

func (p slowProvider) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	select {
	case <-time.After(p.delay):
	case <-ctx.Done():
		return agent.Message{}, ctx.Err()
	}
	return p.inner.Complete(ctx, history)
}

// newDemoAgent crea un agente nuevo por petición, con su propio proveedor falso.
func newDemoAgent(onMessage func(agent.Message)) *agent.Agent {
	scripted := agent.NewScriptedProvider(
		agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
			{ID: "c1", Name: "echo", Arguments: json.RawMessage(`{"text":"hola desde el servicio"}`)},
		}},
		agent.Message{Role: agent.RoleAssistant, Content: "Listo: la tool respondió."},
	)
	a := agent.New(slowProvider{inner: scripted, delay: time.Second}, agent.NewToolRegistry(agent.EchoTool{}), 5)
	a.OnMessage(onMessage)
	return a
}
```

Si tu `EchoTool` vive en otro paquete o con otro nombre, ajusta la importación.

**Por qué así**

- **`main` solo llama a `run()`**, y `run` devuelve un error. Es la forma de que los `defer` se ejecuten: `os.Exit` no los ejecuta (la lección del Día 1 sobre códigos de salida).
- **Escucha en `127.0.0.1` por defecto.** El servicio de la PoC no tiene autenticación, así que no debe quedar expuesto a la red. Para abrirlo hay que cambiar `ADDR` de forma explícita y, antes, resolver el ejercicio de autenticación.
- **`ReadHeaderTimeout` e `IdleTimeout` sí, `WriteTimeout` no.** Un `WriteTimeout` global cortaría cualquier stream largo. Las escrituras se protegen con el plazo por evento de `sseStream`.
- **`signal.NotifyContext`** convierte Ctrl+C y SIGTERM en la cancelación de un contexto.
- **Apagado en dos fases:** `Shutdown` deja de aceptar conexiones y espera a las que están en curso. Si tarda más de 10 segundos, `cancelBase` cancela los contextos de todas las peticiones (gracias a `BaseContext`), los agentes se detienen y `Close` cierra lo que quede.
- **El proveedor lento es falso.** La pausa de un segundo solo sirve para ver el streaming con `curl`. En la PoC 6 se sustituye por un modelo real sin tocar `httpapi`.

**A estudiar:** los campos de `http.Server`, `signal.NotifyContext`, la diferencia entre `Shutdown` y `Close`, y por qué `os.Exit` salta los `defer`.

## 8. Paso 7: Los tests (`internal/httpapi/server_test.go`)

Tres propiedades definen esta PoC y las tres se pueden probar sin pausas arbitrarias: los eventos llegan **antes** de que termine el trabajo, una desconexión **cancela** al agente y los errores **no filtran** detalles.

```go
package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"sandbox/internal/agent"
)

type providerFunc func(ctx context.Context, history []agent.Message) (agent.Message, error)

func (f providerFunc) Complete(ctx context.Context, history []agent.Message) (agent.Message, error) {
	return f(ctx, history)
}

func newServer(p agent.Provider) *Server {
	factory := func(onMessage func(agent.Message)) *agent.Agent {
		a := agent.New(p, agent.NewToolRegistry(agent.EchoTool{}), 5)
		a.OnMessage(onMessage)
		return a
	}
	return New(factory, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func startServer(t *testing.T, s *Server) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	return ts
}

type sseEvent struct {
	Name string
	Data string
}

// readEvent lee un evento SSE completo (hasta la línea en blanco).
func readEvent(r *bufio.Reader) (sseEvent, error) {
	var ev sseEvent
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return ev, err
		}
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if ev.Name != "" {
				return ev, nil
			}
		case strings.HasPrefix(line, "event: "):
			ev.Name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			ev.Data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func postChat(ctx context.Context, t *testing.T, baseURL, body string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/v1/chat", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := resp.Body.Close(); err != nil {
			t.Logf("cerrar cuerpo: %v", err)
		}
	})
	return resp
}

func TestChatStreamsEventsIncrementally(t *testing.T) {
	var calls atomic.Int32
	gate := make(chan struct{})
	p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
		if calls.Add(1) == 1 {
			return agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
				{ID: "c1", Name: "echo", Arguments: json.RawMessage(`{"text":"hola"}`)},
			}}, nil
		}
		select {
		case <-gate:
			return agent.Message{Role: agent.RoleAssistant, Content: "listo"}, nil
		case <-ctx.Done():
			return agent.Message{}, ctx.Err()
		}
	})
	ts := startServer(t, newServer(p))

	// El plazo hace que, si el streaming está roto, el test falle en lugar de colgarse.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := postChat(ctx, t, ts.URL, `{"prompt":"hola"}`)

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, esperado text/event-stream", ct)
	}
	r := bufio.NewReader(resp.Body)

	// Estos dos eventos deben llegar ANTES de liberar la compuerta: eso demuestra el streaming.
	for _, wantRole := range []string{"assistant", "tool"} {
		ev, err := readEvent(r)
		if err != nil {
			t.Fatalf("leyendo un evento antes de la compuerta: %v", err)
		}
		var msg messageEvent
		if err := json.Unmarshal([]byte(ev.Data), &msg); err != nil {
			t.Fatal(err)
		}
		if ev.Name != "message" || msg.Role != wantRole {
			t.Fatalf("evento = %s %+v, esperado message con rol %s", ev.Name, msg, wantRole)
		}
	}

	close(gate)

	ev, err := readEvent(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ev.Data, "listo") {
		t.Errorf("respuesta final = %s, esperado que contenga %q", ev.Data, "listo")
	}
	done, err := readEvent(r)
	if err != nil {
		t.Fatal(err)
	}
	if done.Name != "done" {
		t.Errorf("último evento = %q, esperado done", done.Name)
	}
}

func TestChatCancelsAgentWhenClientDisconnects(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan error, 1)
	p := providerFunc(func(ctx context.Context, _ []agent.Message) (agent.Message, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return agent.Message{}, ctx.Err()
	})
	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	postChat(ctx, t, ts.URL, `{"prompt":"hola"}`)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("el agente no llegó a arrancar")
	}
	cancel() // el cliente se desconecta

	select {
	case err := <-stopped:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("el agente paró con %v, esperado context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("el agente siguió trabajando tras la desconexión del cliente")
	}
}

func TestChatErrorEventDoesNotLeakDetails(t *testing.T) {
	p := providerFunc(func(context.Context, []agent.Message) (agent.Message, error) {
		return agent.Message{}, errors.New("clave interna sk-12345")
	})
	ts := startServer(t, newServer(p))

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp := postChat(ctx, t, ts.URL, `{"prompt":"hola"}`)

	ev, err := readEvent(bufio.NewReader(resp.Body))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Name != "error" {
		t.Fatalf("evento = %q, esperado error", ev.Name)
	}
	if strings.Contains(ev.Data, "sk-12345") {
		t.Errorf("el evento de error filtra detalles internos: %s", ev.Data)
	}
	if !strings.Contains(ev.Data, `"internal"`) {
		t.Errorf("evento de error = %s, esperado el código internal", ev.Data)
	}
}

func TestChatRejectsInvalidRequests(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{"json roto", `{"prompt":`},
		{"prompt vacío", `{"prompt":"   "}`},
		{"campo desconocido", `{"prompt":"hola","extra":1}`},
		{"cuerpo demasiado grande", `{"prompt":"` + strings.Repeat("x", 200) + `"}`},
	}
	s := newServer(providerFunc(func(context.Context, []agent.Message) (agent.Message, error) {
		t.Error("el agente no debe ejecutarse con una petición inválida")
		return agent.Message{}, errors.New("no debería llamarse")
	}))
	s.maxBody = 64
	h := s.Handler()

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/v1/chat", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()

			h.ServeHTTP(rec, req)

			if rec.Code != http.StatusBadRequest {
				t.Errorf("estado = %d, esperado 400", rec.Code)
			}
		})
	}
}

func TestHealthz(t *testing.T) {
	rec := httptest.NewRecorder()

	newServer(nil).Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Errorf("respuesta = %d %q, esperado 200 ok", rec.Code, rec.Body.String())
	}
}
```

**Por qué así**

- **Streaming probado con una compuerta (`gate`).** El proveedor responde de inmediato la primera vez y se bloquea la segunda hasta que el test cierra el canal. El test lee dos eventos antes de liberarlo: si el servidor acumulara la respuesta en un búfer, esas lecturas no completarían y el plazo de 5 segundos haría fallar el test. Es determinista, sin `time.Sleep`.
- **Desconexión probada con dos canales.** `started` confirma que el agente está trabajando antes de desconectar, y `stopped` recibe el error con el que paró. Ambos tienen plazo para que un fallo no cuelgue la suite.
- **El servidor de prueba (`httptest.NewServer`)** es un servidor HTTP real en un puerto local, así que el test atraviesa el middleware y el flush de verdad. `httptest.NewRecorder` se usa solo en las pruebas que no necesitan streaming.
- **El orden de limpieza importa.** `t.Cleanup` ejecuta al revés de cómo se registró: se cierra primero el cuerpo de la respuesta y después el servidor, que espera a las peticiones en curso. Por eso los tests cancelan al cliente antes de terminar.
- **`providerFunc`** es el mismo patrón que `RunnerFunc` de la PoC 3: un tipo función que implementa una interfaz de un método.
- **Los tests de validación** llaman al handler directamente. La rama del tamaño máximo usa `s.maxBody = 64`, posible porque el test vive en el mismo paquete.

**A estudiar:** `net/http/httptest`, `bufio.Reader`, canales como compuertas de sincronización en tests y el orden de `t.Cleanup`.

## 9. Paso 8: Prueba manual con `curl`

En una terminal:

```
go run ./cmd/agentd
```

En otra:

```
curl -N -X POST http://127.0.0.1:8080/v1/chat \
  -H 'Content-Type: application/json' \
  -d '{"prompt":"hola"}'
```

La opción `-N` desactiva el búfer de `curl`; sin ella podrías creer que el servicio no hace streaming. Debes ver los eventos aparecer uno por uno, con un segundo entre ellos:

```
event: message
data: {"role":"assistant","tool_calls":["echo"]}

event: message
data: {"role":"tool","content":"hola desde el servicio","tool_call_id":"c1"}

event: message
data: {"role":"assistant","content":"Listo: la tool respondió."}

event: done
data: {}
```

Pruebas adicionales para anotar en el README:

- `curl -s http://127.0.0.1:8080/healthz` responde `ok`.
- Una petición con `{"prompt":""}` devuelve 400 (usa `curl -i` para ver el estado).
- Interrumpe `curl` con Ctrl+C a mitad de la respuesta y mira en el log del servidor que la petición terminó por cancelación.
- Envía Ctrl+C al servidor durante una petición y comprueba que termina ordenadamente (o forzado, pasados 10 segundos).
- Mide cuánto tarda en llegar el primer evento (`curl -w '%{time_starttransfer}\n'`) y anótalo: es el dato de latencia que importa en un servicio de streaming.

## 10. Paso 9: Ejercicios

1. **Límite de tamaño con el código correcto.** Un cuerpo demasiado grande debería responder 413 y no 400. Usa `errors.As` con `*http.MaxBytesError` para distinguirlo y actualiza el test.
2. **Prueba del `Unwrap`.** Comenta el método `Unwrap` de `statusRecorder` y ejecuta los tests. Debe fallar el de streaming. Anota en el README qué error aparece y por qué.
3. **Concurrencia máxima.** Limita las peticiones simultáneas con un semáforo (un canal con buffer o `golang.org/x/sync/semaphore`) y responde 503 cuando se supere. Escribe el test con la técnica de la compuerta.
4. **Autenticación mínima.** Exige `Authorization: Bearer <token>` con el token leído de una variable de entorno y compáralo con `subtle.ConstantTimeCompare`. Prueba tokens ausentes, incorrectos y correctos. Es el requisito previo para escuchar en cualquier dirección que no sea localhost.
5. **Latidos (heartbeat).** Algunos proxies cierran conexiones inactivas. Envía un comentario SSE (`: ping` seguido de una línea en blanco) cada pocos segundos mientras el agente trabaja y escribe un test con un intervalo corto.
6. **Carga con `-race`.** Lanza 50 peticiones simultáneas contra el servidor de prueba con `errgroup` y comprueba que no hay carreras de datos ni goroutines colgadas.
7. **Apagado ordenado, probado.** Arranca el servidor dentro de un test, inicia una petición larga, llama a `Shutdown` con un plazo corto y verifica que la petición termina por cancelación.
8. **Reconexión.** Investiga el campo `id:` de SSE y la cabecera `Last-Event-ID`. Escribe en el README por qué esta PoC no la implementa y qué haría falta.

## 11. Compuertas y cierre

```
gofmt -l .
go vet ./...
go test -race -count=10 ./...
golangci-lint run
```

El `-count=10` importa aquí por los mismos motivos que en la PoC 3: hay goroutines, canales y red local, y los fallos son intermitentes. Pide a un compañero que revise el handler y el middleware, y anota quién lo hizo y qué propuso.

## 12. Criterios de terminado

- Los eventos llegan de forma incremental (test con compuerta y prueba manual con `curl -N`).
- Una desconexión del cliente cancela al agente, con test.
- Los errores internos no llegan al cliente: solo un código estable.
- Las peticiones inválidas se rechazan antes de abrir el stream, con test.
- Hay logs JSON con un identificador por petición y sin el contenido del prompt.
- El servicio se apaga de forma ordenada y, si se alarga, de forma forzada.
- Los ejercicios 1, 2 y 4 están resueltos o documentados.
- README propio con las cuatro secciones, el formato de los eventos, los límites conocidos (sin autenticación por defecto, sin reconexión) y la latencia medida.

## 13. Riesgos y errores frecuentes

- Un middleware que envuelve el `ResponseWriter` sin `Unwrap` y rompe el streaming sin avisar.
- Un `WriteTimeout` global que corta los streams largos.
- No cancelar el trabajo cuando el cliente se va, y gastar recursos (o dinero, con un modelo real) para nadie.
- Devolver al cliente mensajes de error internos.
- Exponer el servicio en `0.0.0.0` sin autenticación.
- Compartir un agente (o su proveedor falso, que guarda estado) entre peticiones concurrentes.
- Probar el streaming con un cliente que acumula todo en un búfer y concluir que funciona.

## 14. Qué sigue

La PoC 6 sustituye el proveedor falso por un modelo real. `httpapi` y `cmd/agentd` no cambian: solo la función que construye el agente recibe un proveedor distinto. Con un modelo real, la cancelación por desconexión que probaste aquí deja de ser un detalle: evita pagar llamadas que nadie va a leer.
