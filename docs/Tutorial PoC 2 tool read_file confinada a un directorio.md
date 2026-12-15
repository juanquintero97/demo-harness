# Tutorial PoC 2: tool `read_file` confinada a un directorio

Preparado el 14 de diciembre de 2026, como parte de la guía de pruebas de concepto del arnés de agente en Go. Continúa la PoC 1 (bucle del agente con proveedor falso).

## 1. Qué vamos a construir

Una tool que el modelo puede llamar con una ruta y que solo lee archivos dentro de un directorio permitido. Si el modelo, o alguien que le inyecte instrucciones, intenta salir con `../`, rutas absolutas o enlaces simbólicos, la tool falla. Es la primera pieza de seguridad del arnés.

Tiempo orientativo: un día.

## 2. Preparación

Crea la rama `feat/poc-read-file` en `go-sandbox` y esta estructura:

```
internal/tools/readfile/readfile.go
internal/tools/readfile/readfile_test.go
internal/agent/integration_test.go
```

La tool vive fuera de `internal/agent`. Como las interfaces en Go son implícitas, el paquete `readfile` no necesita importar `agent` para cumplir `agent.Tool`.

## 3. Paso 1: El problema y por qué la solución obvia falla

La tentación es validar la ruta como texto con `strings.HasPrefix(ruta, base)`. Eso es inseguro:

- Con base `/data/app`, la ruta `/data/app-secreto/x` empieza con ese prefijo y está fuera.
- `/data/app/../otro` también cumple el prefijo antes de limpiarla.
- No ve los enlaces simbólicos: un enlace dentro de la base puede apuntar a `/etc/passwd`.

Hay dos enfoques correctos:

1. **Validación léxica:** `filepath.IsLocal(name)` (desde Go 1.20) rechaza rutas absolutas y las que escapan con `..`. Es útil, pero no ve los enlaces simbólicos.
2. **Acceso confinado:** `os.OpenRoot(dir)` (desde Go 1.24) devuelve un `*os.Root` cuyos métodos solo acceden a archivos bajo ese directorio, y comprueban también los enlaces simbólicos al resolver la ruta.

Usaremos el segundo, y los tests decidirán si de verdad se comporta como esperas.

**A estudiar**

- Documentación del paquete `os`: `OpenRoot` y el tipo `Root`.
- Artículo del Blog de Go sobre `os.Root` ("Traversal-resistant file APIs").
- `path/filepath`: `IsLocal`, `Clean`, `Rel`.

## 4. Paso 2: La tool (`readfile.go`)

```go
package readfile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

const DefaultMaxBytes = 64 * 1024

var ErrTooLarge = errors.New("read_file: el archivo supera el tamaño máximo")

// Tool lee archivos de texto dentro de un directorio base.
type Tool struct {
	root     *os.Root
	maxBytes int64
}

func New(baseDir string, maxBytes int64) (*Tool, error) {
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, fmt.Errorf("read_file: abrir directorio base: %w", err)
	}
	return &Tool{root: root, maxBytes: maxBytes}, nil
}

func (t *Tool) Close() error { return t.root.Close() }

func (*Tool) Name() string { return "read_file" }

func (t *Tool) Execute(ctx context.Context, args json.RawMessage) (result string, err error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}

	var in struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal(args, &in); err != nil {
		return "", fmt.Errorf("read_file: argumentos inválidos: %w", err)
	}
	if in.Path == "" {
		return "", errors.New("read_file: el campo path es obligatorio")
	}

	f, err := t.root.Open(in.Path)
	if err != nil {
		return "", fmt.Errorf("read_file: no se pudo abrir %q: %w", in.Path, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("read_file: cerrar %q: %w", in.Path, cerr)
		}
	}()

	data, err := io.ReadAll(io.LimitReader(f, t.maxBytes+1))
	if err != nil {
		return "", fmt.Errorf("read_file: leer %q: %w", in.Path, err)
	}
	if int64(len(data)) > t.maxBytes {
		return "", ErrTooLarge
	}
	return string(data), nil
}
```

**Por qué así**

- `os.Root` se guarda en el struct: se abre una vez en `New` y se reutiliza. Como mantiene un descriptor abierto, la tool necesita un `Close()` y quien la cree debe llamarlo.
- Límite de bytes con `LimitReader(f, max+1)`: leer un byte más del máximo permite distinguir "cabe exacto" de "se pasa" sin cargar el archivo entero en memoria. Un archivo de varios gigabytes no puede tumbar el agente.
- Retornos con nombre y `defer`: el error de `Close` se propaga sin pisar uno anterior, y evita el aviso `errcheck` que aparece en el repositorio base.
- Los mensajes de error incluyen la ruta que pidió el modelo, que ya conoce, y no la ruta absoluta de la máquina. Los tests comprueban que no se filtra el directorio base.
- `ctx.Err()` primero: igual que el mock de la PoC 1, respeta la cancelación aunque la lectura sea rápida.
- El receptor sin nombre en `(*Tool) Name()` indica que el método no usa el receptor.

**A estudiar**

- `io.Reader`, `io.LimitReader` e `io.ReadAll`.
- Retornos con nombre y `defer` con funciones anónimas.
- Errores con `%w` frente a errores centinela.

## 5. Paso 3: Los tests (`readfile_test.go`)

La regla de oro de esta PoC: un test de seguridad debe poder fallar. Si el archivo secreto no existe donde el ataque lo busca, el test pasa por la razón equivocada (el archivo no existe) y no demuestra nada. Por eso el secreto va en el directorio padre de la base.

```go
package readfile

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const secret = "SECRETO-FUERA-DE-LA-BASE"

func mustWrite(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup crea: parent/secreto.txt (fuera) y parent/base/... (permitido).
func setup(t *testing.T) (base, outsideFile string) {
	t.Helper()
	parent := t.TempDir()
	base = filepath.Join(parent, "base")
	outsideFile = filepath.Join(parent, "secreto.txt")

	mustWrite(t, outsideFile, secret)
	mustWrite(t, filepath.Join(base, "a.txt"), "hola")
	mustWrite(t, filepath.Join(base, "sub", "b.txt"), "anidado")

	if err := os.Symlink(outsideFile, filepath.Join(base, "enlace")); err != nil {
		t.Fatal(err)
	}
	return base, outsideFile
}

func TestExecute(t *testing.T) {
	base, outsideFile := setup(t)
	tool, err := New(base, 100)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tool.Close() })

	tests := []struct {
		name    string
		path    string
		want    string
		wantErr bool
	}{
		{name: "archivo normal", path: "a.txt", want: "hola"},
		{name: "subdirectorio", path: "sub/b.txt", want: "anidado"},
		{name: "sube con ..", path: "../secreto.txt", wantErr: true},
		{name: "sube escondido", path: "sub/../../secreto.txt", wantErr: true},
		{name: "ruta absoluta fuera", path: outsideFile, wantErr: true},
		{name: "enlace simbólico hacia fuera", path: "enlace", wantErr: true},
		{name: "no existe", path: "nada.txt", wantErr: true},
		{name: "path vacío", path: "", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			args, _ := json.Marshal(map[string]string{"path": tc.path})

			got, err := tool.Execute(context.Background(), args)

			if (err != nil) != tc.wantErr {
				t.Fatalf("error = %v, wantErr = %v", err, tc.wantErr)
			}
			if tc.wantErr {
				if strings.Contains(got, secret) {
					t.Fatalf("¡se filtró el secreto en el resultado!")
				}
				if err != nil && strings.Contains(err.Error(), base) {
					t.Errorf("el error revela el directorio base: %v", err)
				}
				return
			}
			if got != tc.want {
				t.Errorf("contenido = %q, esperado %q", got, tc.want)
			}
		})
	}
}

func TestExecuteTooLarge(t *testing.T) {
	base, _ := setup(t)
	mustWrite(t, filepath.Join(base, "grande.txt"), strings.Repeat("x", 101))

	tool, err := New(base, 100)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tool.Close() })

	args, _ := json.Marshal(map[string]string{"path": "grande.txt"})
	_, err = tool.Execute(context.Background(), args)

	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("error = %v, esperado ErrTooLarge", err)
	}
}
```

**Por qué así**

- `t.TempDir()` crea un directorio temporal que Go borra al terminar el test, así no ensucias el disco y los tests no interfieren entre sí.
- `t.Helper()` hace que los fallos señalen la línea del test y no la del ayudante.
- Cada caso hostil comprueba tres cosas: que hay error, que el contenido secreto no aparece y que el error no revela el directorio base.
- El caso del límite está en un test aparte porque necesita un archivo concreto. Usa justo 101 bytes contra un máximo de 100 para probar el borde.
- `t.Cleanup` cierra el `Root` aunque el test falle.
- Prueba de que los tests sirven: cambia temporalmente la implementación por un `os.ReadFile(filepath.Join(base, in.Path))` y comprueba que los casos de `..`, la ruta absoluta y el enlace fallan. Si siguieran pasando, el test no protegería nada. Es una técnica de pruebas de mutación manuales.

**A estudiar**

- `testing`: `t.TempDir`, `t.Cleanup`, `t.Helper`.
- Permisos de archivos en octal (`0o755`, `0o644`).
- `os.Symlink` y `filepath.Join`.

## 6. Paso 4: Conectarla al agente (`internal/agent/integration_test.go`)

Un test externo (`package agent_test`) puede importar `readfile` sin crear ciclos de dependencias, y además demuestra que la interfaz se cumple.

```go
package agent_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"sandbox/internal/agent"
	"sandbox/internal/tools/readfile"
)

// Comprobación en compilación: *readfile.Tool cumple agent.Tool.
var _ agent.Tool = (*readfile.Tool)(nil)

func TestAgentUsesReadFile(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "nota.txt"), []byte("contenido de la nota"), 0o644); err != nil {
		t.Fatal(err)
	}
	tool, err := readfile.New(base, readfile.DefaultMaxBytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tool.Close() })

	args, _ := json.Marshal(map[string]string{"path": "nota.txt"})
	p := agent.NewScriptedProvider(
		agent.Message{Role: agent.RoleAssistant, ToolCalls: []agent.ToolCall{
			{ID: "c1", Name: "read_file", Args: args},
		}},
		agent.Message{Role: agent.RoleAssistant, Content: "ya leí la nota"},
	)

	a := agent.New(p, agent.NewRegistry(tool), 5)
	msgs, err := a.Run(context.Background(), []agent.Message{{Role: agent.RoleUser, Content: "lee la nota"}})
	if err != nil {
		t.Fatal(err)
	}

	toolMsg := msgs[2]
	if toolMsg.Role != agent.RoleTool || !strings.Contains(toolMsg.Content, "contenido de la nota") {
		t.Errorf("mensaje de tool inesperado: %+v", toolMsg)
	}
}
```

**Por qué así**

- La línea `var _ agent.Tool = (*readfile.Tool)(nil)` es un idioma de Go: si `readfile.Tool` deja de cumplir la interfaz, el proyecto no compila y lo sabes al instante.
- El paquete externo `agent_test` verifica el contrato público, tal como lo vería otro equipo.
- El test confirma lo que importa para el arnés: la tool real funciona dentro del bucle sin cambiar una línea de `agent`.

**A estudiar**

- Paquetes de test internos frente a externos (`package x` y `package x_test`).
- La asignación en blanco para comprobar interfaces en compilación.
- El identificador `_`.

## 7. Paso 5: Ejercicios

1. **Enlace simbólico interno:** crea un enlace dentro de la base que apunte a otro archivo dentro de la base. ¿La tool lo lee o lo rechaza? Decide cuál es el comportamiento deseado y fija esa decisión en un test.
2. **Directorio en vez de archivo:** pide `sub`. ¿Qué error devuelve? Conviértelo en un mensaje claro para el modelo.
3. **Archivo vacío y archivo binario:** ¿qué devuelve la tool? Decide si un binario debe rechazarse (pista: `utf8.Valid`).
4. **Nombres con caracteres raros:** rutas con espacios, con el byte nulo (`\x00`) y muy largas.
5. **Comparación:** escribe una versión alternativa con `filepath.IsLocal` y `os.ReadFile`, y haz que pase la misma tabla de tests. ¿Cuál falla? (Pista: el enlace simbólico.) Anota en el README por qué elegiste `os.Root`.

## 8. Compuertas y revisión

```
gofmt -l .
go vet ./...
go test -race ./...
golangci-lint run
```

Esta PoC toca seguridad, así que antes de darla por cerrada pide a un compañero que revise los casos de prueba y proponga ataques que no se te ocurrieron. Una persona con otra mirada encuentra huecos que tú no ves. Anota en el README qué ataques cubre la tool y cuáles no (por ejemplo, la lectura de archivos sensibles que sí están dentro de la base).

## 9. Criterios de terminado

- Todos los intentos de escapar del directorio fallan y los tests lo demuestran.
- Los errores no revelan el directorio base de la máquina.
- Hay un test de integración con el bucle de la PoC 1.
- Los ejercicios 1 a 5 están resueltos o documentados en el README.
- Las compuertas de calidad pasan y existe el README de la PoC.

## 10. Riesgos y errores frecuentes

- Validar con `strings.HasPrefix` sobre la ruta como texto.
- Tests de seguridad que no pueden fallar, porque el archivo secreto no está donde el ataque lo busca.
- Olvidar `Close()` sobre el `Root` y dejar descriptores abiertos.
- Errores que revelan rutas internas al modelo.
- Dar por buena la tool sin una segunda revisión humana.

## 11. Qué sigue

Con la PoC 2 terminada, el arnés ya tiene un bucle y una tool real y segura. La PoC 3 (subagentes en paralelo) ejecuta varias instancias del bucle a la vez, y la PoC 4 (cliente MCP) añade tools que vienen de servidores externos, donde las lecciones de seguridad de esta PoC se vuelven aún más importantes.
