# Go para Desarrolladores TypeScript: Principios y Patrones en las PoC

> Documento técnico conciso que mapea conceptos Go usados en las 6 PoC a equivalentes TypeScript.

---

## 1. Sistema de Tipos

### Tipos Básicos

| Go | TypeScript | Nota |
|---|---|---|
| `string` | `string` | Inmutable en ambos |
| `int`, `int64` | `number` | Go tiene tamaños explícitos |
| `float64` | `number` | |
| `bool` | `boolean` | |
| `byte` | `number` | Alias de `uint8` |
| `rune` | `number` | Code point Unicode (equivale a `string` de 1 char en TS) |

### Tipos Compuestos

```go
// Struct = Interface + Constructor (clase anémica)
type Agent struct {
    Provider Provider  // Interfaz
    Tools    map[string]ToolExecutor
    MaxIter  int
}

// Slice = Array dinámico (como `T[]` en TS)
var messages []Message

// Map = Record<string, T> / Map<string, T>
tools := make(map[string]ToolExecutor)

// Puntero = Referencia mutable (como objeto en TS)
// Go: pasar puntero para mutar; TS: objetos ya son referencia
func (a *Agent) SetMaxIter(n int) { a.MaxIter = n }
```

### Diferencia Clave: **Valor vs Referencia**

```go
// Go: TODOS los parámetros son POR VALOR
func modify(s string) { s = "nuevo" }     // Copia el string
func modifyPtr(s *string) { *s = "nuevo" } // Modifica el original
func modifySlice(s []int) { s[0] = 99 }    // Copia el header del slice, pero apunta al MISMO array subyacente
```

> **Analogía TS**: En TS, `string`/`number`/`boolean` son primitivos (valor). Objetos/Arrays son referencias. En Go, **todo** es valor, pero slices/maps/channels son "headers" que apuntan a datos compartidos.

---

## 2. Variables y Declaraciones

```go
// Declaración + inferencia (:= solo dentro de funciones)
msg := "hola"        // string
count := 42          // int
provider := NewProvider() // *Provider (puntero)

// Declaración explícita
var maxIter int = 10
var tools map[string]ToolExecutor

// Múltiple asignación
a, b := 1, 2
user, err := getUser(id)  // Patrón idiomático: valor, error

// Constantes (evalúan en compile-time)
const MaxBody = 1 << 20  // 1 MiB
const (
    StatusOK = 200
    StatusError = 500
)
```

> **TS**: `const`/`let` + inferencia. Go usa `:=` para "declarar e inferir" (solo 1ª vez), `var` para declarar sin inicializar o tipo explícito.

---

## 3. Funciones vs Métodos

### Funciones (como `function` en TS)

```go
// Función pura
func Add(a, b int) int {
    return a + b
}

// Múltiples retornos (patrón error)
func Divide(a, b float64) (float64, error) {
    if b == 0 {
        return 0, errors.New("división por cero")
    }
    return a / b, nil
}

// Variadic (como rest parameters `...args`)
func Sum(nums ...int) int {
    total := 0
    for _, n := range nums {
        total += n
    }
    return total
}

// Función como valor (first-class citizen)
type Handler func(ctx context.Context, req Request) Response
```

### Métodos (asociados a un tipo - **receiver**)

```go
// Value receiver: copia el struct (como `this` inmutable)
func (a Agent) GetMaxIter() int {
    return a.MaxIter
}

// Pointer receiver: muta el original (como `this` normal)
// REGLA: Usa pointer receiver si el método muta O si el struct es grande
func (a *Agent) SetMaxIter(n int) {
    a.MaxIter = n
}

// Método en interfaz (implementación implícita)
func (p *OpenRouterProvider) Complete(ctx context.Context, history []Message) (Message, error) {
    // ...
}
```

> **TS**: `class Agent { getMaxIter() {} setMaxIter() {} }`. En Go no hay clases: defines métodos **fuera** del struct. El receiver `(a *Agent)` equivale a `this` en TS.

---

## 4. Interfaces (Contratos Implícitos)

```go
// Definición: solo firma, sin "implements"
type Provider interface {
    Complete(ctx context.Context, history []Message) (Message, error)
}

// Implementación IMPLÍCITA: si tienes el método, implementas la interfaz
type MockProvider struct {
    responses []Message
}

func (m *MockProvider) Complete(ctx context.Context, history []Message) (Message, error) {
    // ...
}

// Uso: variable de tipo interfaz acepta CUALQUIER cosa con ese método
var provider Provider = &MockProvider{...}
var provider Provider = &OpenRouterProvider{...}
```

> **TS**: `interface Provider { complete(ctx, history): Promise<Message> }` + `class MockProvider implements Provider`. **Diferencia clave**: Go no requiere `implements` - es **duck typing estático**. Si camina como pato, es pato.

### Interface Vacía = `any` / `unknown`

```go
func PrintAny(v interface{}) {  // Go < 1.18
    fmt.Println(v)
}

func PrintAny(v any) {  // Go 1.18+ (alias de interface{})
    fmt.Println(v)
}

// Type assertion (como narrowing en TS)
func process(v any) {
    if s, ok := v.(string); ok {
        fmt.Println("Es string:", s)
    }
    // Type switch
    switch x := v.(type) {
    case string:
        fmt.Println("string")
    case int:
        fmt.Println("int")
    }
}
```

---

## 5. Genéricos (Go 1.18+)

```go
// Tipo genérico
type Result[T any] struct {
    Value T
    Err   error
}

// Función genérica
func Map[T, U any](slice []T, fn func(T) U) []U {
    result := make([]U, len(slice))
    for i, v := range slice {
        result[i] = fn(v)
    }
    return result
}

// Constraint (como `extends` en TS)
type Number interface {
    ~int | ~int64 | ~float64
}

func Sum[T Number](nums []T) T {
    var total T
    for _, n := range nums {
        total += n
    }
    return total
}
```

> **TS**: `type Result<T> = { value: T; error: Error }`, `function map<T,U>(arr: T[], fn: (t: T) => U): U[]`. Go usa `any` como constraint base, `~` para tipos subyacentes.

---

## 6. Manejo de Errores (Patrón Central)

```go
// Error es una INTERFAZ (no clase)
type error interface {
    Error() string
}

// Crear errores
err := errors.New("algo falló")
err = fmt.Errorf("falló en %s: %w", paso, errOriginal)  // %w = wrap (unwrapable)

// Verificar errores
if err != nil {
    return fmt.Errorf("handler: %w", err)  // Siempre wrap con %w
}

// Comprobar tipo específico (errors.Is / errors.As)
if errors.Is(err, context.DeadlineExceeded) {
    return "timeout"
}
var maxErr *MaxBytesError
if errors.As(err, &maxErr) {
    return http.StatusRequestEntityTooLarge
}

// Custom error type
type ToolNotFoundError struct {
    Name string
}
func (e *ToolNotFoundError) Error() string {
    return "tool not found: " + e.Name
}
```

> **TS**: `throw new Error()`, `try/catch`. **Go**: No hay exceptions. Errores son **valores** que se retornan y verifican explícitamente. `%w` permite cadena de causales (`errors.Is/As` = `instanceof` + unwrapping).

---

## 7. Context (Cancelación y Timeouts)

```go
// context.Context = señal de cancelación + valores request-scoped
ctx := context.Background()           // Raíz vacía
ctx, cancel := context.WithCancel(ctx) // Manual
ctx, cancel := context.WithTimeout(ctx, 5*time.Second) // Auto-cancela
defer cancel()  // ¡SIEMPRE liberar!

// En funciones: SIEMPRE primer parámetro
func Process(ctx context.Context, data string) error {
    select {
    case <-ctx.Done():
        return ctx.Err()  // context.Canceled o context.DeadlineExceeded
    case result := <-doWork(data):
        return result
    }
}

// Valores en context (solo datos request-scoped: logger, request_id)
type ctxKey struct{}
ctx = context.WithValue(ctx, ctxKey{}, logger)
logger := ctx.Value(ctxKey{}).(*slog.Logger)
```

> **TS**: `AbortSignal` + `AbortController` para cancelación. `context` en Go es **omnipresente**: primer parámetro en TODA función que puede bloquear. No hay `async/await` - la cancelación es cooperativa vía `ctx.Done()` channel.

---

## 8. Concurrencia: Goroutines + Channels

```go
// Goroutine = hilo verde (lightweight thread)
// go fn() lanza función concurrentemente
go func() {
    result := heavyWork()
    ch <- result  // Enviar a canal
}()

// Canal = cola tipada y sincrónica (backpressure incluido)
ch := make(chan Result)      // Sin buffer: bloquea hasta receiver
ch := make(chan Result, 10)  // Con buffer: no bloquea hasta lleno

// Recibir
result := <-ch

// Select = Promise.race / select multiplexado
select {
case result := <-ch1:
    // ...
case result := <-ch2:
    // ...
case <-ctx.Done():
    return ctx.Err()
case <-time.After(5 * time.Second):
    return errors.New("timeout")
}

// Patrones comunes:
// - Worker pool: errgroup.WithContext + SetLimit
// - Fan-out/fan-in: múltiples goroutines -> un canal
// - Pipeline: ch1 -> process -> ch2 -> process -> ch3
```

> **TS**: `Promise`/`async-await` para async. `Worker` threads para CPU. **Go**: Goroutines son **baratas** (2KB stack inicial, crecen). Canales son **primitivas de sincronización**, no solo paso de mensajes. `select` = multiplexación nativa.

### errgroup (Patrón PoC 3)

```go
g, ctx := errgroup.WithContext(ctx)
g.SetLimit(10)  // Máximo 10 concurrentes

for _, task := range tasks {
    g.Go(func() error {
        return doTask(ctx, task)
    })
}

if err := g.Wait(); err != nil {
    // Primer error cancela todo (ctx cancelado)
    return err
}
```

---

## 9. Paquetes e Importaciones

### Estructura

```
demo-harness/
├── go.mod              // module github.com/user/demo-harness
├── internal/           // PRIVADO: no importable desde fuera del módulo
│   ├── agent/
│   │   ├── types.go    // package agent
│   │   └── loop.go
│   ├── httpapi/
│   │   ├── server.go   // package httpapi
│   │   └── mock_tool.go
│   └── tools/
│       └── read_file.go
├── cmd/
│   ├── agentd/
│   │   └── main.go     // package main (ejecutable)
│   └── sse-demo/
│       └── main.go
└── docs/
```

### Reglas de Visibilidad

```go
// Exportado (public): Primera letra MAYÚSCULA
type Agent struct {
    Provider Provider  // Campo exportado
    MaxIter  int       // Exportado
    logger   *slog.Logger  // NO exportado (minúscula)
}

func NewAgent(p Provider) *Agent {  // Función exportada
    return &Agent{Provider: p}
}

func (a *Agent) Run(ctx context.Context) error {  // Método exportado
    // ...
}

// No exportado (private): minúscula
func internalHelper() { }  // Solo visible en MISMO paquete
```

### Importaciones

```go
import (
    "context"           // Stdlib
    "encoding/json"
    "net/http"
    "time"

    "github.com/gin-gonic/gin"  // Terceros

    "demo-harness/internal/agent"      // Mismo módulo
    "demo-harness/internal/httpapi"

    . "demo-harness/internal/tools"  // DOT import (evitar - pollution namespace)
    tools "demo-harness/internal/tools"  // Alias (útil para colisiones)
)
```

> **TS**: `import { Agent } from './agent'`. **Go**: Paquetes = directorios. `internal/` = **enforced privacy** (compilador prohíbe importar desde fuera del módulo). Mayúscula = `export`, minúscula = `private`.

---

## 10. Estructuras de Control

```go
// If con inicializador (alcance limitado a bloque)
if err := doSomething(); err != nil {
    return err
}
// err no existe aquí

// Switch sin expresión (como if-else chain)
switch {
case errors.Is(err, context.Canceled):
    return "cancelado"
case errors.Is(err, context.DeadlineExceeded):
    return "timeout"
default:
    return "interno"
}

// Switch con tipo (type switch)
switch v := value.(type) {
case string:
    // v es string
case int:
    // v es int
default:
    // v es interface{}
}

// For = único bucle (while, for, for-range)
for i := 0; i < 10; i++ { }  // Clásico
for condition { }             // While
for { }                       // Infinite
for i, v := range slice { }   // Range (índice, valor)
for k, v := range map { }     // Range map (key, value)
for _, v := range slice { }   // Ignorar índice con _

// Break/Continue con labels
outer:
for i := 0; i < 10; i++ {
    for j := 0; j < 10; j++ {
        if j == 5 {
            break outer
        }
    }
}
```

---

## 11. Defer (Limpieza Garantizada)

```go
func Process() error {
    f, err := os.Open("file.txt")
    if err != nil {
        return err
    }
    defer f.Close()  // Se ejecuta al RETURN de la función (LIFO)

    // Múltiples defer: se ejecutan en orden INVERSO
    defer fmt.Println("primero")
    defer fmt.Println("segundo")
    // Output: "segundo", "primero"

    // Defer con función anónima para capturar valores
    start := time.Now()
    defer func() {
        fmt.Println("duración:", time.Since(start))
    }()

    return doWork(f)
}
```

> **TS**: `try { } finally { }` o `using` (propuesta). **Go**: `defer` es a nivel **función**, no bloque. Se usa para: cerrar archivos, liberar locks, medir tiempo, recuperar panics.

---

## 12. Patrones en las PoC (Mapa Rápido)

| Patrón | PoC | Archivo Clave | Descripción |
|---|---|---|---|
| **Interface Segregation** | 1 | `agent/types.go` | `Provider` con 1 método |
| **Mock-First** | 1 | `agent/mock_provider.go` | Implementación fake para tests |
| **Path Traversal Defense** | 2 | `tools/read_file.go` | `Clean` + `Abs` + `Rel` + `EvalSymlinks` |
| **io.LimitReader** | 2 | `tools/read_file.go` | Límite tamaño streaming |
| **errgroup + SetLimit** | 3 | `subagent/runner.go` | Concurrencia controlada + cancelación cascada |
| **JSON-RPC 2.0 over stdio** | 4 | `mcp/client.go` | `os/exec` + `json.RawMessage` |
| **ResponseController** | 5 | `httpapi/server.go` | `SetWriteDeadline` + `Flush` por evento |
| **Middleware Unwrap** | 5 | `httpapi/server.go` | `statusRecorder.Unwrap()` crítico |
| **DTOs Separados** | 5 | `httpapi/server.go` | `chatRequest` vs `agent.Message` |
| **Error Code Mapping** | 5 | `httpapi/server.go` | `errorCode()` sin filtrar detalles |
| **Gate Pattern Tests** | 5 | `httpapi/server_test.go` | `chan struct{}` para streaming determinístico |
| **OpenAI-compatible API** | 6 | `provider/openrouter.go` | Function calling + SSE streaming |
| **godotenv** | 6 | `cmd/openrouter-demo` | Carga `.env` silenciosa |

---

## 13. Convenciones del Proyecto (Style Guide)

```go
// Nombrado
// - Paquetes: minúscula, una palabra (agent, httpapi, tools)
// - Interfaces: sustantivo + er (Provider, Runner, Executor)
// - Structs: sustantivo (Agent, Server, Config)
// - Constructores: New + Tipo (NewAgent, NewServer)
// - Métodos booleanos: HasX, IsX, CanX
// - Getters: GetX() o directamente campo exportado

// Errores
// - Siempre wrap: return fmt.Errorf("contexto: %w", err)
// - Sentinel errors para casos esperados: var ErrNotFound = errors.New("not found")
// - Custom types para errores con datos: type NotFoundError struct{ Resource string }

// Context
// - SIEMPRE primer parámetro: func Do(ctx context.Context, ...)
// - Pass-through: no almacenar en structs

// Testing
// - t.Helper() en helpers
// - t.Cleanup() para teardown
// - Table-driven tests
// - -race -count=20 en CI

// Logging (slog)
// - Structured: logger.Info("msg", "key", value)
// - Levels: Debug, Info, Warn, Error
// - Request-scoped via context.Value
```

---

## 14. Temas para Profundizar

### Prioridad Alta (Uso Diario)
1. **Escape Analysis** - Cuándo Go aloca en heap vs stack (afecta performance)
2. **Memory Layout** - Struct padding, alineación, `//go:noescape`
3. **Channel Internals** - Buffering, select implementation, deadlocks comunes
4. **Interface Implementation** - Method sets, pointer vs value receiver rules
5. **Generics Monomorphization** - Code bloat, compile times, type erasure vs specialization

### Prioridad Media (Arquitectura)
6. **Testing Patterns** - `testing.TB`, `testify` vs stdlib, fuzzing (`go test -fuzz`)
7. **Build Constraints** - `//go:build`, tags, conditional compilation
8. **Modules & Versioning** - `go.work`, `replace`, `retract`, minimal version selection
9. **Profiling** - `pprof`, `trace`, `runtime/metrics`, `go tool pprof`
10. **Unsafe** - `unsafe.Pointer`, `uintptr`, cuando es necesario (raro)

### Prioridad Avanzada
11. **Runtime Scheduler** - G-M-P model, work stealing, preemption
12. **Garbage Collector** - Tri-color mark-sweep, write barriers, GOGC tuning
13. **CGO** - Llamar C, overhead, threading model
14. **Assembly** - `GOARCH`, plan9 syntax, SIMD
15. **Compiler Directives** - `//go:inline`, `//go:noinline`, `//go:nosplit`

---

## 15. Recursos Recomendados

| Recurso | Tipo | Enfoque |
|---|---|---|
| **Effective Go** | Doc oficial | Idiomas, patrones, convenciones |
| **Go by Example** | Tutorial interactivo | Snippets por concepto |
| **Go Generics Tutorial** | Blog Go | Genéricos prácticos |
| **Uber Go Style Guide** | Style guide | Estándares enterprise |
| **Dave Cheney: "Go is not good"** | Charla | Crítica honesta, tradeoffs |
| **Bill Kennedy: "Ultimate Go"** | Curso pago | Internals, performance, engineering |
| **golang.org/x/tools/gopls** | LSP | IDE support, refactoring |

---

## Apéndice: Cheatsheet Rápido TS → Go

```typescript
// TS                                    // Go
interface Provider {                   type Provider interface {
  complete(ctx, hist): Message           Complete(ctx context.Context, hist []Message) (Message, error)
}                                      }

class MockProvider implements Provider { type MockProvider struct { ... }
  complete() { ... }                     func (m *MockProvider) Complete(...) (Message, error) { ... }
}                                      }

const provider: Provider = new MockProvider()  var provider Provider = &MockProvider{...}

try { ... } catch (e) { }              if err := do(); err != nil { return err }

async function fetch() { ... }         func fetch() (Result, error) { ... }  // No async

Promise.all([p1, p2])                  g := errgroup.Group{}; g.Go(...); g.Wait()

AbortController / signal               ctx, cancel := context.WithCancel(context.Background())

type Result<T> = { v: T; e: Error }    type Result[T any] struct { Value T; Err error }

const x = 1                            const x = 1  // o x := 1

let y = 2                              y := 2

const arr = [1,2,3]                    arr := []int{1,2,3}  // slice

const obj = { a: 1 }                   obj := struct{ A int }{A: 1}

Object.keys(obj)                       // No hay reflection trivial; usar maps o struct tags

JSON.stringify(obj)                    json.Marshal(obj)

fetch(url).then(r => r.json())         resp, _ := http.Get(url); defer resp.Body.Close(); json.NewDecoder(resp.Body).Decode(&v)
```

---

*Documento generado para el proyecto demo-harness (6 PoC completadas). Última actualización: 2026-12-15*