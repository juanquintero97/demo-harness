# Tutorial PoC 1: bucle del agente con proveedor falso

Preparado el 11 de diciembre de 2026, como parte de la guía de pruebas de concepto del arnés de agente en Go.

## 1. Qué vamos a construir

Un agente que repite este ciclo hasta que el modelo deja de pedir tools:

```
historial → proveedor.Complete() → ¿pidió tools? → sí: ejecutarlas, añadir resultados, repetir
                                                  → no: terminar
```

Todo vive en `sandbox/internal/agent/`, en una rama `feat/poc-agent-loop`. Escribe el código tú mismo en lugar de pegarlo: así fijas la sintaxis, y el "por qué" de cada paso importa más que el código.

Archivos que crearás: `types.go`, `provider.go`, `tool.go`, `scripted.go`, `agent.go` y `agent_test.go`.

Tiempo orientativo: medio día para los pasos 1 a 4 y un día para el bucle y los tests.

## 2. Preparación

- En `go-sandbox`, crea la rama con `git switch -c feat/poc-agent-loop` (si el repositorio aún no tiene Git, inicialízalo antes).
- Crea la carpeta `internal/agent/`.
- El módulo se llama `sandbox`, así que el paquete se importará como `sandbox/internal/agent`.

## 3. Paso 1: Los tipos del dominio (`types.go`)

```go
package agent

import "encoding/json"

type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// ToolCall es lo que el modelo pide ejecutar.
type ToolCall struct {
	ID   string
	Name string
	Args json.RawMessage
}

// Message es una entrada del historial de la conversación.
type Message struct {
	Role       Role
	Content    string
	ToolCalls  []ToolCall // solo en mensajes del asistente
	ToolCallID string     // solo en mensajes RoleTool
}
```

**Por qué así**

- `Role` como tipo propio evita que escribas `"assitant"` y el compilador no se queje. Con constantes, un error de tipeo no compila.
- `ToolCall.ID` es lo que permite emparejar cada resultado con la llamada que lo originó. Cuando el modelo pide dos tools a la vez, el `ToolCallID` del mensaje de resultado indica a cuál responde.
- `Args` es `json.RawMessage` porque cada tool conoce su propio esquema. El bucle no debería interpretar los argumentos, solo pasarlos. Con `map[string]any` perderías el tipado y cada tool tendría que hacer aserciones de tipo.
- Un mensaje del asistente sin `ToolCalls` (slice `nil`) significa "respuesta final". No hace falta un campo extra para eso.

**A estudiar**

- `type X string` con constantes (el patrón "enum" de Go).
- Tags de struct y `encoding/json` (`json.RawMessage`, `Unmarshal`).
- El valor cero de cada tipo: un slice `nil` funciona con `len` y con `for`.

## 4. Paso 2: La interfaz del proveedor (`provider.go`)

```go
package agent

import "context"

// Provider es lo único que el bucle necesita saber del modelo.
type Provider interface {
	Complete(ctx context.Context, history []Message) (Message, error)
}
```

**Por qué así**

- En Go la interfaz la define quien la usa. Por eso vive junto al bucle y no junto a una implementación concreta. Mañana el proveedor real (PoC 6) la cumplirá sin saber que existe.
- Un solo método hace trivial escribir mocks. Una interfaz grande te obliga a implementar métodos que el test no usa.
- `context.Context` va primero por convención: permite cancelar y poner plazos sin cambiar la firma después.
- Devuelve `Message` y no un tipo especial: el bucle decide si seguir mirando si `ToolCalls` está vacío.

**A estudiar**

- Interfaces implícitas (Tour de Go, sección "Interfaces").
- La sección "Interfaces and other types" de Effective Go.
- El proverbio "accept interfaces, return structs".

## 5. Paso 3: Tools y registro (`tool.go`)

```go
package agent

import (
	"context"
	"encoding/json"
	"fmt"
)

type Tool interface {
	Name() string
	Execute(ctx context.Context, args json.RawMessage) (string, error)
}

type Registry struct {
	tools map[string]Tool
}

func NewRegistry(tools ...Tool) *Registry {
	r := &Registry{tools: make(map[string]Tool, len(tools))}
	for _, t := range tools {
		r.tools[t.Name()] = t
	}
	return r
}

func (r *Registry) Get(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// EchoTool devuelve el texto recibido; sirve para probar el bucle.
type EchoTool struct{}

func (EchoTool) Name() string { return "echo" }

func (EchoTool) Execute(_ context.Context, args json.RawMessage) (string, error) {
	var in struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("echo: argumentos inválidos: %w", err)
	}
	return in.Text, nil
}
```

**Por qué así**

- El registro es un `map` porque el modelo identifica la tool por nombre. La búsqueda con `t, ok := r.tools[name]` distingue "no existe" de "existe pero vacía", una forma de manejar ausencia muy común en Go.
- `NewRegistry(tools ...Tool)` usa parámetros variádicos: llamarlo con cero, una o varias tools queda natural.
- `EchoTool` no tiene campos, así que su receptor es un valor vacío. Es la tool más simple posible y sirve para validar el bucle sin depender de nada externo.
- El `%w` envuelve el error original para no perder la causa. Es la regla del plan del equipo: nunca descartar errores.
- Decisión de diseño: si una tool falla o no existe, el error se devuelve al modelo como resultado, en vez de abortar el bucle. Así un agente real puede corregirse. Se implementa en el Paso 5.

**A estudiar**

- `map` y la forma `v, ok`.
- Parámetros variádicos.
- El paquete `errors` y `%w` (Blog de Go: "Working with Errors in Go 1.13").
- Tags de struct JSON.

## 6. Paso 4: El proveedor falso (`scripted.go`)

```go
package agent

import (
	"context"
	"errors"
	"slices"
)

var ErrScriptExhausted = errors.New("scripted provider: no quedan respuestas")

// ScriptedProvider devuelve respuestas programadas, en orden.
type ScriptedProvider struct {
	responses []Message
	next      int
	Calls     [][]Message // historial recibido en cada llamada
}

func NewScriptedProvider(responses ...Message) *ScriptedProvider {
	return &ScriptedProvider{responses: responses}
}

func (p *ScriptedProvider) Complete(ctx context.Context, history []Message) (Message, error) {
	if err := ctx.Err(); err != nil {
		return Message{}, err
	}
	p.Calls = append(p.Calls, slices.Clone(history))
	if p.next >= len(p.responses) {
		return Message{}, ErrScriptExhausted
	}
	msg := p.responses[p.next]
	p.next++
	return msg, nil
}
```

**Por qué así**

- Receptor por puntero (`*ScriptedProvider`): el método modifica `next` y `Calls`. Con receptor por valor, trabajarías sobre una copia y el índice nunca avanzaría. Pruébalo quitando el `*` y mira qué falla.
- `slices.Clone(history)` es crucial. Un slice es una ventana sobre un arreglo compartido, y si guardaras `history` sin copiar, los `append` posteriores del bucle podrían alterar lo que registraste. La copia congela lo que recibió en ese momento y permite verificar en los tests qué se le envió al modelo.
- `ErrScriptExhausted` es un error centinela: una variable de paquete que los tests comparan con `errors.Is`. Es mejor que entrar en pánico cuando el script se queda corto.
- Se revisa `ctx.Err()` primero para que el mock se comporte como un proveedor real ante una cancelación.

**A estudiar**

- Receptores por valor y por puntero (Tour de Go, sección "Methods").
- El artículo del Blog de Go "Go Slices: usage and internals", por el tema del arreglo compartido.
- Errores centinela y `errors.Is`.

**Checkpoint.** Antes de seguir, ejecuta `go build ./...` y `go vet ./...`. Si algo no compila, corrígelo aquí y no después.

## 7. Paso 5: El bucle (`agent.go`)

```go
package agent

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

var ErrMaxIterations = errors.New("agent: se superó el máximo de iteraciones")

type Agent struct {
	provider      Provider
	tools         *Registry
	maxIterations int
}

func New(p Provider, tools *Registry, maxIterations int) *Agent {
	return &Agent{provider: p, tools: tools, maxIterations: maxIterations}
}

// Run ejecuta el bucle y devuelve el historial completo.
func (a *Agent) Run(ctx context.Context, history []Message) ([]Message, error) {
	msgs := slices.Clone(history)

	for i := range a.maxIterations {
		if err := ctx.Err(); err != nil {
			return msgs, fmt.Errorf("agent: contexto cancelado: %w", err)
		}

		reply, err := a.provider.Complete(ctx, msgs)
		if err != nil {
			return msgs, fmt.Errorf("agent: el proveedor falló (iteración %d): %w", i+1, err)
		}
		msgs = append(msgs, reply)

		if len(reply.ToolCalls) == 0 {
			return msgs, nil // respuesta final
		}
		for _, call := range reply.ToolCalls {
			msgs = append(msgs, a.runTool(ctx, call))
		}
	}
	return msgs, ErrMaxIterations
}

func (a *Agent) runTool(ctx context.Context, call ToolCall) Message {
	var content string
	if tool, ok := a.tools.Get(call.Name); !ok {
		content = fmt.Sprintf("error: la tool %q no existe", call.Name)
	} else if out, err := tool.Execute(ctx, call.Args); err != nil {
		content = "error: " + err.Error()
	} else {
		content = out
	}
	return Message{Role: RoleTool, ToolCallID: call.ID, Content: content}
}
```

**Por qué así**

- Límite de iteraciones: un modelo real puede entrar en un ciclo pidiendo tools sin parar. El límite convierte un bucle infinito en un error explícito y barato.
- `for i := range a.maxIterations` recorre un entero, disponible desde Go 1.22.
- Se comprueba el contexto al inicio de cada vuelta, así una cancelación se detecta rápido sin esperar a que el proveedor la note.
- `slices.Clone(history)` al entrar evita modificar el slice del llamador, un efecto secundario sorpresivo.
- Se devuelve `msgs` incluso en error: quien llama puede registrar hasta dónde llegó la conversación.
- Los errores de tool vuelven al modelo como mensaje `RoleTool` (decisión del Paso 3). En cambio, el error del proveedor sí aborta, porque sin respuesta no hay cómo continuar.
- El `%w` conserva la causa, así que `errors.Is(err, context.Canceled)` funcionará más arriba.

**A estudiar**

- El `for` en Go, incluido `range` sobre enteros.
- `context` (Blog de Go: "Go Concurrency Patterns: Context").
- El `if` con inicialización (`if x, ok := ...; !ok {`).
- La envoltura de errores con `%w`.

## 8. Paso 6: Los tests (`agent_test.go`)

```go
package agent

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
)

func roles(msgs []Message) []Role {
	out := make([]Role, len(msgs))
	for i, m := range msgs {
		out[i] = m.Role
	}
	return out
}

func echoCall(id, text string) ToolCall {
	args, _ := json.Marshal(map[string]string{"text": text})
	return ToolCall{ID: id, Name: "echo", Args: args}
}

func TestAgentRun(t *testing.T) {
	tests := []struct {
		name      string
		script    []Message
		maxIter   int
		wantRoles []Role // nil: no se comprueba
		wantLast  string
		wantErr   error
	}{
		{
			name:      "respuesta directa",
			script:    []Message{{Role: RoleAssistant, Content: "hola"}},
			maxIter:   5,
			wantRoles: []Role{RoleUser, RoleAssistant},
			wantLast:  "hola",
		},
		{
			name: "una tool y respuesta final",
			script: []Message{
				{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c1", "eco")}},
				{Role: RoleAssistant, Content: "listo"},
			},
			maxIter:   5,
			wantRoles: []Role{RoleUser, RoleAssistant, RoleTool, RoleAssistant},
			wantLast:  "listo",
		},
		{
			name: "supera el máximo de iteraciones",
			script: []Message{
				{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c1", "a")}},
				{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c2", "b")}},
				{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c3", "c")}},
			},
			maxIter: 2,
			wantErr: ErrMaxIterations,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := NewScriptedProvider(tc.script...)
			a := New(p, NewRegistry(EchoTool{}), tc.maxIter)

			got, err := a.Run(context.Background(), []Message{{Role: RoleUser, Content: "hola"}})

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, esperado %v", err, tc.wantErr)
			}
			if tc.wantRoles != nil && !slices.Equal(roles(got), tc.wantRoles) {
				t.Errorf("roles = %v, esperado %v", roles(got), tc.wantRoles)
			}
			if tc.wantLast != "" && got[len(got)-1].Content != tc.wantLast {
				t.Errorf("último mensaje = %q, esperado %q", got[len(got)-1].Content, tc.wantLast)
			}
		})
	}
}

func TestAgentRunSendsFullHistory(t *testing.T) {
	p := NewScriptedProvider(
		Message{Role: RoleAssistant, ToolCalls: []ToolCall{echoCall("c1", "eco")}},
		Message{Role: RoleAssistant, Content: "listo"},
	)
	a := New(p, NewRegistry(EchoTool{}), 5)

	if _, err := a.Run(context.Background(), []Message{{Role: RoleUser, Content: "hola"}}); err != nil {
		t.Fatal(err)
	}
	if len(p.Calls) != 2 || len(p.Calls[0]) != 1 || len(p.Calls[1]) != 3 {
		t.Errorf("historiales recibidos con tamaños inesperados: %d llamadas", len(p.Calls))
	}
}

func TestAgentRunCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	a := New(NewScriptedProvider(), NewRegistry(), 5)
	_, err := a.Run(ctx, []Message{{Role: RoleUser, Content: "hola"}})

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, esperado context.Canceled", err)
	}
}
```

**Por qué así**

- Los tests de tabla permiten añadir un caso nuevo con unas pocas líneas. `t.Run` da a cada caso su propio nombre en la salida.
- `errors.Is(err, tc.wantErr)` cubre también el caso sin error, porque `errors.Is(nil, nil)` es verdadero.
- Se comparan los roles y no el contenido completo, porque la secuencia de roles es la prueba más clara de que el bucle hace lo correcto.
- El segundo test verifica lo que el proveedor recibió: 1 mensaje en la primera llamada y 3 en la segunda. Demuestra que el historial crece bien, y aquí se ve el valor de `slices.Clone` en el mock.
- El tercero prueba la cancelación con un contexto ya cancelado, sin esperas ni `time.Sleep`.

**A estudiar**

- El paquete `testing` (`t.Fatalf` frente a `t.Errorf`).
- Subtests con `t.Run`.
- El paquete `slices`.
- `context.WithCancel`.

## 9. Paso 7: Ejercicios para completar la PoC

Los tests anteriores cubren cuatro de los siete casos de la guía. Añade tú los que faltan:

1. **Dos tools en el mismo turno:** un mensaje del asistente con dos `ToolCalls`. Verifica que aparecen dos mensajes `RoleTool` y que cada `ToolCallID` coincide con su llamada.
2. **Tool inexistente:** el modelo pide `"no_existe"`. Verifica que el bucle no aborta y que el mensaje de resultado empieza con `error:`.
3. **Error del proveedor:** crea en el test un tipo `errProvider` que devuelva un error fijo y comprueba con `errors.Is` que el error original sigue accesible.
4. **Argumentos inválidos para `echo`:** `Args` con un JSON roto. Comprueba que el resultado vuelve al modelo como error.

## 10. Compuertas y cierre

Ejecuta al final de cada etapa:

```
gofmt -l .
go vet ./...
go test -race ./...
golangci-lint run
```

Cuando todo esté en verde, escribe el README de la PoC con cuatro secciones: qué probaste, qué aprendiste, qué quedó pendiente y cómo ejecutarlo. Incluye la decisión sobre los errores de tools.

## 11. Criterios de terminado

- Un test ejecuta el bucle completo con el mock y verifica la secuencia de mensajes.
- El límite de iteraciones evita bucles infinitos y está probado.
- Los siete casos de la guía tienen test.
- Las compuertas de calidad pasan sin avisos en el código propio.
- Existe un README de la PoC.

## 12. Riesgos y errores frecuentes

- Interfaces demasiado grandes que dificultan los mocks.
- Olvidar el límite de iteraciones y dejar un bucle sin fin.
- Guardar el historial sin copiarlo (aliasing de slices) y obtener datos alterados en los tests.
- Usar receptor por valor en el mock y no entender por qué el índice no avanza.
- Ignorar errores con `_` fuera de los casos puntuales de los tests.

## 13. Qué sigue

Con la PoC 1 terminada, el bucle queda como base para las demás: las tools seguras (PoC 2) se enchufan al registro, los subagentes (PoC 3) ejecutan instancias del bucle en paralelo, el microservicio (PoC 5) lo expone por HTTP y el proveedor real (PoC 6) sustituye al mock sin cambiar el bucle.
