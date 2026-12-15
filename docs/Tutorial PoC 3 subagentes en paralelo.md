# Tutorial PoC 3: subagentes en paralelo

Preparado el 15 de diciembre de 2026, como parte de la guía de pruebas de concepto del arnés de agente en Go. Se apoya en el bucle de la PoC 1 (`internal/agent`).

## 1. Qué vamos a construir

Un orquestador que ejecuta varias tareas a la vez, cada una con su propio agente, y que:

- devuelve los resultados **en el orden de entrada**, aunque terminen en otro orden;
- respeta un **límite de concurrencia**;
- **cancela a todos** los demás si uno falla;
- pasa los tests con `-race`.

Tiempo orientativo: 1 a 2 días. Rama `feat/poc-subagents`.

```
internal/subagent/subagent.go
internal/subagent/subagent_test.go
internal/subagent/agent_runner.go
internal/subagent/agent_runner_test.go
```

## 2. Paso 0: Preparación

`errgroup` no viene en la biblioteca estándar, sino en el módulo oficial `golang.org/x/sync`:

```
go get golang.org/x/sync
```

Revisa que `go.mod` lo liste y anota la versión en el README de la PoC.

**A estudiar:** goroutines (Tour de Go, sección "Concurrency") y por qué una goroutine sin control de su ciclo de vida es una fuga en potencia.

## 3. Paso 1: Por qué `errgroup` y no `sync.WaitGroup`

Con `WaitGroup` tendrías que escribir tú el manejo del primer error, la cancelación del resto y el límite de concurrencia. `errgroup.Group` resuelve las tres cosas:

- `errgroup.WithContext(ctx)` devuelve un contexto que se cancela cuando falla la primera goroutine o cuando `Wait` retorna.
- `g.SetLimit(n)` hace que `g.Go` se bloquee si ya hay `n` goroutines activas.
- `g.Wait()` espera a todas y devuelve el primer error no nulo.

**A estudiar:** la documentación del paquete `errgroup`, el artículo del Blog de Go "Go Concurrency Patterns: Pipelines and cancellation" y la charla de Rob Pike "Concurrency Is Not Parallelism".

## 4. Paso 2: Tipos y errores (`subagent.go`)

```go
package subagent

import (
	"context"
	"errors"
	"fmt"

	"golang.org/x/sync/errgroup"
)

var ErrInvalidConcurrency = errors.New("subagent: la concurrencia máxima debe ser mayor que cero")

// Task es el trabajo que recibe un subagente.
type Task struct {
	ID     string
	Prompt string
}

// Result es lo que devuelve un subagente que terminó bien.
type Result struct {
	TaskID string
	Output string
}

// Runner ejecuta una tarea. Se define aquí, donde se consume.
type Runner interface {
	Run(ctx context.Context, task Task) (string, error)
}

// RunnerFunc permite usar una función como Runner (igual que http.HandlerFunc).
type RunnerFunc func(ctx context.Context, task Task) (string, error)

func (f RunnerFunc) Run(ctx context.Context, task Task) (string, error) {
	return f(ctx, task)
}
```

**Por qué así**

- `Runner` es una interfaz de un método, como `Provider` en la PoC 1: el orquestador no sabe si detrás hay un agente real o uno falso.
- `RunnerFunc` es un patrón clásico de Go: un tipo función que implementa una interfaz. Hace los tests muy cortos, porque defines el comportamiento en una función anónima.
- `ErrInvalidConcurrency` es un error centinela, como los que ya usaste en `readfile`.

**A estudiar:** tipos función con métodos (`http.HandlerFunc` es el ejemplo canónico).

## 5. Paso 3: El orquestador (`subagent.go`, continuación)

```go
type Orchestrator struct {
	runner Runner
	limit  int
}

func New(r Runner, maxConcurrency int) (*Orchestrator, error) {
	if maxConcurrency <= 0 {
		return nil, ErrInvalidConcurrency
	}
	return &Orchestrator{runner: r, limit: maxConcurrency}, nil
}

// RunAll ejecuta las tareas en paralelo. Los resultados conservan el orden de entrada.
// Si una tarea falla, cancela las demás y devuelve el primer error.
func (o *Orchestrator) RunAll(ctx context.Context, tasks []Task) ([]Result, error) {
	results := make([]Result, len(tasks))

	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(o.limit)

	for i, task := range tasks {
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			out, err := o.runner.Run(gctx, task)
			if err != nil {
				return fmt.Errorf("subagent %q: %w", task.ID, err)
			}
			results[i] = Result{TaskID: task.ID, Output: out}
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return results, err
	}
	return results, nil
}
```

**Por qué así**

- **Un slice con un índice por goroutine.** Cada goroutine escribe solo en `results[i]`, una posición distinta, así que no hay carrera de datos y no necesitas un `Mutex`. Además el orden de salida es el de entrada sin ordenar nada. Con un canal de resultados tendrías que reordenarlos.
- **Variable del bucle.** Desde Go 1.22 cada iteración tiene su propia `i` y su propia `task`, así que la closure es segura. Antes de 1.22 este mismo código era un error clásico; en código antiguo verás la copia manual `i, task := i, task`.
- **Se usa `gctx` y no `ctx`** al llamar al runner: así la cancelación por fallo llega a las tareas en curso.
- **La comprobación `gctx.Err()` al inicio** evita lanzar trabajo nuevo cuando el grupo ya fue cancelado. Es importante con `SetLimit`: las tareas que esperaban turno arrancan después de la cancelación.
- **Se devuelve `results` incluso con error:** las tareas que sí terminaron conservan su resultado y el resto queda con el valor cero. Anota en el README qué decisión tomas y por qué.
- **`%w` con el ID de la tarea:** el error identifica qué subagente falló sin perder la causa para `errors.Is`.
- **Qué devuelve `Wait` cuando varias fallan:** solo el primero. Piensa qué pierdes con eso (ejercicio 2).

**A estudiar:** carreras de datos y por qué escribir en índices distintos es seguro (The Go Memory Model, go.dev/ref/mem), el detector de carreras (go.dev/doc/articles/race\_detector) y la semántica de la variable de bucle en Go 1.22.

## 6. Paso 4: Los tests (`subagent_test.go`)

Los tests de concurrencia deben ser deterministas: prueban propiedades que siempre se cumplen y no dependen de cuánto tarde cada goroutine.

```go
package subagent

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

var errBoom = errors.New("boom")

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-time.After(d):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestRunAllKeepsInputOrder(t *testing.T) {
	// Las primeras tareas tardan más: terminan en orden inverso al de entrada.
	delays := map[string]time.Duration{
		"t0": 40 * time.Millisecond,
		"t1": 30 * time.Millisecond,
		"t2": 20 * time.Millisecond,
		"t3": 10 * time.Millisecond,
	}
	r := RunnerFunc(func(ctx context.Context, task Task) (string, error) {
		if err := sleep(ctx, delays[task.ID]); err != nil {
			return "", err
		}
		return "out-" + task.ID, nil
	})
	tasks := []Task{{ID: "t0"}, {ID: "t1"}, {ID: "t2"}, {ID: "t3"}}

	o, err := New(r, len(tasks))
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.RunAll(context.Background(), tasks)
	if err != nil {
		t.Fatal(err)
	}

	for i, res := range got {
		if res.TaskID != tasks[i].ID || res.Output != "out-"+tasks[i].ID {
			t.Errorf("resultado %d = %+v, esperado el de %s", i, res, tasks[i].ID)
		}
	}
}

func TestRunAllCancelsOthersOnFailure(t *testing.T) {
	var started, cancelled atomic.Int32
	r := RunnerFunc(func(ctx context.Context, task Task) (string, error) {
		started.Add(1)
		if task.ID == "bad" {
			return "", errBoom
		}
		<-ctx.Done() // espera a ser cancelada
		cancelled.Add(1)
		return "", ctx.Err()
	})
	tasks := []Task{{ID: "a"}, {ID: "bad"}, {ID: "b"}}
	o, err := New(r, len(tasks))
	if err != nil {
		t.Fatal(err)
	}

	// El plazo evita que un orquestador defectuoso deje el test colgado.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_, err = o.RunAll(ctx, tasks)

	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, esperado errBoom", err)
	}
	// Todas las tareas que llegaron a arrancar (menos "bad") vieron la cancelación.
	if got, want := cancelled.Load(), started.Load()-1; got != want {
		t.Errorf("tareas canceladas = %d, esperado %d", got, want)
	}
}

func TestRunAllRespectsConcurrencyLimit(t *testing.T) {
	var current, maxSeen atomic.Int32
	r := RunnerFunc(func(ctx context.Context, task Task) (string, error) {
		n := current.Add(1)
		defer current.Add(-1)
		for {
			m := maxSeen.Load()
			if n <= m || maxSeen.CompareAndSwap(m, n) {
				break
			}
		}
		return "ok", sleep(ctx, 10*time.Millisecond)
	})
	tasks := make([]Task, 10)
	for i := range tasks {
		tasks[i] = Task{ID: string(rune('a' + i))}
	}

	o, err := New(r, 3)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := o.RunAll(context.Background(), tasks); err != nil {
		t.Fatal(err)
	}

	if got := maxSeen.Load(); got > 3 {
		t.Errorf("concurrencia máxima observada = %d, el límite era 3", got)
	}
}

func TestRunAllWithCancelledContextRunsNothing(t *testing.T) {
	var calls atomic.Int32
	r := RunnerFunc(func(context.Context, Task) (string, error) {
		calls.Add(1)
		return "", nil
	})
	o, err := New(r, 2)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err = o.RunAll(ctx, []Task{{ID: "a"}, {ID: "b"}})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, esperado context.Canceled", err)
	}
	if calls.Load() != 0 {
		t.Errorf("el runner se ejecutó %d veces con el contexto ya cancelado", calls.Load())
	}
}

func TestRunAllEmpty(t *testing.T) {
	o, err := New(RunnerFunc(func(context.Context, Task) (string, error) { return "", nil }), 2)
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.RunAll(context.Background(), nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("got = %v, err = %v; esperado vacío y sin error", got, err)
	}
}

func TestNewRejectsInvalidConcurrency(t *testing.T) {
	for _, n := range []int{0, -1} {
		if _, err := New(nil, n); !errors.Is(err, ErrInvalidConcurrency) {
			t.Errorf("New(nil, %d) error = %v, esperado ErrInvalidConcurrency", n, err)
		}
	}
}
```

**Por qué así**

- `sync/atomic` con los tipos `atomic.Int32` (desde Go 1.19) para contadores compartidos. Un `int` normal modificado desde varias goroutines es una carrera de datos que `-race` detectaría.
- **Orden de entrada:** los retardos hacen que las tareas terminen al revés. Si la implementación devolviera resultados en orden de llegada, el test fallaría.
- **Cancelación:** la comprobación `cancelled == started-1` es determinista. No importa en qué orden arranquen las goroutines: cualquiera que arranque y se quede esperando debe ver la cancelación. El `WithTimeout` evita que, si rompes el orquestador, el test cuelgue la suite entera.
- **Límite:** el test solo comprueba la cota superior, y un orquestador secuencial también lo pasaría. Es una limitación consciente que se cierra en el ejercicio 3.
- **`sleep` con `select`:** respeta la cancelación en lugar de dormir a ciegas, como haría un subagente real.

Ejecútalos muchas veces para cazar problemas intermitentes:

```
go test -race -count=50 ./internal/subagent
```

**A estudiar:** `sync/atomic`, `select` con `ctx.Done()`, `time.After` y la opción `-count` de `go test`.

## 7. Paso 5: Conectarlo con el agente (`agent_runner.go`)

```go
package subagent

import (
	"context"

	"sandbox/internal/agent"
)

// AgentRunner ejecuta cada tarea con su propio agente.
type AgentRunner struct {
	// NewAgent construye un agente nuevo para cada tarea.
	NewAgent func(task Task) *agent.Agent
}

func (r AgentRunner) Run(ctx context.Context, task Task) (string, error) {
	a := r.NewAgent(task)
	msgs, err := a.Run(ctx, []agent.Message{{Role: agent.RoleUser, Content: task.Prompt}})
	if err != nil {
		return "", err
	}
	return msgs[len(msgs)-1].Content, nil
}
```

Su test (ajusta los nombres a tu API, por ejemplo `agent.NewToolRegistry`):

```go
func TestAgentRunnerRunsSubagentsInParallel(t *testing.T) {
	runner := AgentRunner{NewAgent: func(task Task) *agent.Agent {
		p := agent.NewScriptedProvider(
			agent.Message{Role: agent.RoleAssistant, Content: "listo " + task.ID},
		)
		return agent.New(p, agent.NewToolRegistry(), 5)
	}}
	o, err := New(runner, 3)
	if err != nil {
		t.Fatal(err)
	}
	tasks := []Task{{ID: "a", Prompt: "hola"}, {ID: "b", Prompt: "hola"}, {ID: "c", Prompt: "hola"}}

	got, err := o.RunAll(context.Background(), tasks)
	if err != nil {
		t.Fatal(err)
	}
	for i, res := range got {
		if want := "listo " + tasks[i].ID; res.Output != want {
			t.Errorf("resultado %d = %q, esperado %q", i, res.Output, want)
		}
	}
}
```

**Por qué así**

- **Un agente nuevo por tarea, con su propio proveedor.** `ScriptedProvider` guarda estado (`next` y `Calls`) y no es seguro para uso concurrente. Compartir uno entre goroutines es una carrera de datos. Que el constructor reciba la tarea permite además personalizar cada subagente.
- **`subagent` importa `agent`**, no al revés. La dependencia apunta del orquestador (capa superior) al bucle (capa inferior).

**Prueba de que entendiste la carrera:** crea un único `ScriptedProvider` fuera de la función `NewAgent`, compártelo entre las tres tareas y ejecuta `go test -race`. Debe fallar. Lee el informe del detector: indica qué goroutines tocaron qué campo y en qué línea. Saber leer ese informe es la habilidad más útil de la PoC.

**A estudiar:** el informe del detector de carreras, y la diferencia entre un tipo seguro para uso concurrente y uno que no lo es (la documentación de la biblioteca estándar lo indica en cada tipo).

## 8. Paso 6: Ejercicios

1. **Cancelación del padre durante la ejecución.** Cancela el contexto a mitad de camino con un runner lento y comprueba que `RunAll` retorna y que ningún runner sigue trabajando.
2. **Todos los errores y no solo el primero.** Escribe una variante `RunAllBestEffort` que no cancele a los demás y devuelva los errores combinados con `errors.Join`. Compara con el modo fail-fast: ¿cuál conviene en un arnés real y cuándo?
3. **Cerrar la brecha del límite.** Usa un runner que espere en un canal hasta que haya `limit` tareas activas a la vez (una barrera). Así el test fallaría con un orquestador secuencial. Cuida que no cuelgue si falla.
4. **Pánicos.** Haz que un runner llame a `panic` y observa qué pasa con el programa completo. Luego envuelve la llamada con `recover` y conviértelo en un error de esa tarea, sin tumbar a las demás.
5. **Tiempo por tarea.** Añade un plazo opcional por subagente con `context.WithTimeout` dentro del wrapper y comprueba que una tarea lenta falla sin afectar al resto cuando uses el modo best-effort.
6. **Comparación de tiempos.** Mide con `testing.B` o con `time.Since` cuánto tarda el mismo trabajo con límite 1 y con límite 4. Anótalo en el README: es el dato que se mostrará al líder.

## 9. Compuertas y cierre

```
gofmt -l .
go vet ./...
go test -race -count=20 ./...
golangci-lint run
```

El `-count=20` distingue esta PoC de las anteriores, porque los fallos de concurrencia son intermitentes. Un test que pasa una vez no demuestra nada.

## 10. Criterios de terminado

- Los seis tests pasan con `-race -count=50`.
- Está demostrado que compartir un `ScriptedProvider` produce una carrera (Paso 5) y anotado en el README.
- Los ejercicios 1 a 4 están resueltos o documentados.
- README propio con las cuatro secciones, la decisión sobre resultados parciales y los tiempos del ejercicio 6.
- Sin goroutines huérfanas: al volver `RunAll`, todas terminaron (`g.Wait()` lo garantiza por construcción; explícalo en el README).

## 11. Riesgos habituales

- Variables compartidas modificadas desde varias goroutines sin sincronizar.
- Un test que "pasa" porque el planificador tuvo suerte.
- Olvidar la comprobación de `gctx.Err()` y lanzar trabajo tras una cancelación.
- Un `Mutex` donde bastaba escribir en un índice propio.

## 12. Qué sigue

Con el orquestador listo, la PoC 4 añade tools que vienen de servidores MCP externos, y la PoC 5 expone el agente por HTTP con streaming. Ambas pueden ejecutar varios agentes concurrentes sin cambios en el orquestador.
