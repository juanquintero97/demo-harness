# Revisión de `demo-harness`

Revisión del código entregado el 17 de diciembre de 2026, preparada el 18 de diciembre de 2026.

## 1. Alcance y limitaciones

- **Qué se revisó:** tools (`read_file`, `write_file`, `csv_file`, `fetch`), bucle del agente, subagentes, cliente MCP, servicio HTTP con SSE, proveedor de modelo y `agentd`.
- **Qué no se revisó:** la carpeta `docs/` ni `presentation.html`.
- **No se ejecutó el código.** La revisión se hizo leyendo el código, porque el entorno de revisión no tiene la toolchain de Go. Cada hallazgo incluye un test o una comprobación para confirmarlo o descartarlo en tu máquina. Los tests existentes pasan con `go test -race -count=5 ./...` (resultado que pegaste).
- **Lint:** `golangci-lint run` reporta 39 avisos (37 `errcheck`, 1 `staticcheck`, 1 `unused`).

## 2. Lo que está bien

- Arquitectura coherente: interfaces pequeñas, `Secret` para la llave, reintentos con `Retry-After`, SSE con `ResponseController`, apagado ordenado y escucha en `127.0.0.1` por defecto.
- Todos los paquetes con tests pasan con el detector de carreras.
- El alcance superó el de las PoC: nuevas tools, streaming del modelo y cliente MCP propio. Esas ampliaciones explican casi todos los hallazgos de este documento, porque abren superficies de ataque que las PoC no tenían.

## 3. Resumen de hallazgos

| # | Severidad | Área | Hallazgo |
| --- | --- | --- | --- |
| 1 | Crítico | Bucle del agente | El modelo recibe un mensaje vacío cuando una tool falla |
| 2 | Crítico | `fetch` | SSRF, redirecciones sin validar, lista bloqueada eludible y riesgo de exfiltración |
| 3 | Crítico | `write_file`, `csv_file` | Escritura fuera de la base mediante enlaces simbólicos y ventana entre comprobar y abrir |
| 4 | Alto | Cliente MCP | Pánico al cerrar, `stderr` sin leer, límite de 64 KB, entorno heredado |
| 5 | Alto | Streaming del proveedor | Argumentos de tools mal reconstruidos y cortes silenciosos |
| 6 | Alto | Subagentes | `Run` enmascara la causa real; `RunWithPartialResults` no es best-effort |
| 7 | Medio | `read_file`, `csv_file`, `httpapi` | FIFO, rutas absolutas filtradas, valores por defecto, validaciones |
| 8 | Medio | Calidad | 39 avisos del linter |

## 4. Críticos (arreglar antes de la demo)

### 4.1 El modelo nunca ve los errores de las tools

Todas las tools devuelven los fallos como `ToolResult{Error: "..."}, nil`. Pero el bucle (`internal/agent/loop.go`) y su copia en `httpapi.AgentRunner` solo copian `result.Content` al mensaje, y en un fallo `Content` está vacío. El modelo recibe un mensaje de tool vacío cuando intenta salir del directorio, lee un archivo inexistente o falla un `fetch`, y no puede corregirse. En la demo de seguridad “el error vuelve al modelo”, eso no ocurre.

Ningún test lo detecta porque los tests de integración solo cubren el camino feliz con `read_file`.

```go
func toolMessage(call ToolCall, res ToolResult) Message {
	content := res.Content
	if res.Error != "" {
		content = "error: " + res.Error
	}
	return Message{Role: RoleTool, ToolCallID: call.ID, Content: content}
}
```

**Acciones**

- Usar esta función en los dos bucles.
- Eliminar la copia de `httpapi.AgentRunner` y hacer que `httpapi` reutilice el bucle de `internal/agent` con un observador. Hoy cualquier arreglo hay que hacerlo dos veces.
- Test nuevo: un agente con `read_file` y un script que pide `../secreto.txt`; comprobar que el mensaje de tool que llega al proveedor empieza con `error:`.

### 4.2 `fetch` permite SSRF y exfiltración

Es el riesgo más grave del proyecto. Por defecto la tool acepta cualquier dominio, método y cabecera.

- **SSRF.** No bloquea `127.0.0.1`, redes privadas ni `169.254.169.254` (metadatos de nube). El propio servicio, en `127.0.0.1:8080`, es alcanzable.
- **Redirecciones.** El `http.Client` las sigue sin revalidar, así que una URL permitida puede redirigir a una interna.
- **Lista bloqueada eludible.** La comparación usa `parsedURL.Host`, que incluye el puerto: `http://dominio-bloqueado.com:80/` pasa. Además `HasSuffix` distingue mayúsculas y la igualdad no.
- **Exfiltración.** `agentd` registra `read_file` y `fetch` a la vez. Una página o archivo con instrucciones maliciosas puede pedir leer un documento y enviarlo por POST a un servidor del atacante. Datos privados, contenido no confiable y salida a internet en el mismo agente es la combinación que hay que evitar.
- **Condición de carrera.** `if e.client == nil { e.client = ... }` se ejecuta sin protección desde varias goroutines. `-race` no lo ve porque ningún test llama a `Execute` en paralelo.

```go
func newSafeClient(timeout time.Duration, validate func(*url.URL) error) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		// Control corre tras resolver el DNS: bloquea también el rebinding.
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			ip, err := netip.ParseAddr(host)
			if err != nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
				ip.IsUnspecified() || ip.IsMulticast() {
				return fmt.Errorf("destino no permitido: %s", host)
			}
			return nil
		},
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: &http.Transport{DialContext: dialer.DialContext},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return errors.New("demasiadas redirecciones")
			}
			return validate(req.URL) // la misma validación que la URL inicial
		},
	}
}
```

**Acciones**

- Crear el cliente en `NewFetchTool`, no de forma perezosa.
- Comparar con `parsedURL.Hostname()` y normalizar a minúsculas.
- Lista de dominios permitidos obligatoria: lista vacía debe significar “tool deshabilitada”, no “todo permitido”.
- Solo `GET` por defecto y sin cabeceras personalizadas (en especial `Authorization` y `Cookie`).
- Marcar la salida como contenido no confiable y avisar cuando se trunca (hoy se corta en silencio).
- Para la demo, no registrar `fetch` y `read_file` en el mismo agente, o exigir confirmación humana para `fetch`.
- Tests: tabla con `http://127.0.0.1`, `http://localhost`, `http://[::1]`, `http://169.254.169.254`, un dominio bloqueado con puerto, y un servidor `httptest` que redirige a una dirección interna. Más una prueba con 20 `Execute` en paralelo bajo `-race`.

### 4.3 `write_file` y `csv_file` pueden escribir fuera de la base

- **`write_file` no comprueba enlaces simbólicos.** Si el espacio de trabajo contiene un enlace a un directorio externo, `salida/x.txt` escribe fuera. Esto ya lo resolvía `os.Root` en la PoC 2.
- **`csv_file` valida con `EvalSymlinks`,** pero para un archivo que aún no existe `EvalSymlinks` devuelve error. El código trata `IsNotExist` como “todo bien” y crea el archivo con `os.Create` sin haber resuelto el directorio padre. Un enlace a un directorio externo en medio del camino se salta la protección.
- **Comprobar y luego abrir** (`EvalSymlinks` y después `os.Open`) deja una ventana en la que alguien puede cambiar el enlace. Es lo que `os.Root` elimina.
- **Escrituras no atómicas.** `os.WriteFile` y `os.Create` truncan antes de escribir: si algo falla a medias, se pierde el archivo.

```go
func TestWriteFileDoesNotFollowSymlinkOutside(t *testing.T) {
	base, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(base, "salida")); err != nil {
		t.Fatal(err)
	}
	// ...crea la tool sobre base y ejecuta write_file con path "salida/x.txt"...
	if _, err := os.Stat(filepath.Join(outside, "x.txt")); err == nil {
		t.Fatal("la tool escribió fuera de la base")
	}
}
```

**Acciones**

- Repetir el mismo test para `csv_file` con `salida/x.csv`.
- Crear un paquete pequeño `internal/safefs` basado en `os.Root` y usarlo en `read_file`, `write_file` y `csv_file`. Desde Go 1.25 `Root` incorpora más métodos (por ejemplo `MkdirAll`, `WriteFile`, `Rename`); confirmarlo en pkg.go.dev/os.
- Escribir a un archivo temporal y renombrar, para que las escrituras sean atómicas.

## 5. Altos

### 5.1 Cliente MCP (`internal/mcp/client.go`)

- **Pánico al cerrar con una llamada en curso.** `Close` cierra los canales de `pending`. `sendRequest` lee `resp := <-respCh` y luego hace `resp.Error`, con `resp` nulo. Además `readLoop` puede enviar a un canal recién cerrado, y una petición posterior a `Close` escribe en un mapa `nil`.
- **El `stderr` del servidor nunca se lee.** Si el servidor escribe mucho, el pipe se llena y se bloquea.
- **`bufio.Scanner` tiene un tope de 64 KB por línea.** Una respuesta mayor hace que `Scan` falle, `readLoop` termina en silencio y las peticiones pendientes esperan para siempre si el contexto no tiene plazo.
- **Escrituras concurrentes a `stdin` sin mutex:** por encima de 4 KB un pipe no garantiza atomicidad y las líneas JSON pueden mezclarse.
- **`initialized` y `serverInfo`** se leen y escriben sin sincronización.
- **Entorno heredado.** `exec.Command` sin `Env` hereda todo, y `agentd` carga `.env` con `godotenv`, así que `LLM_API_KEY` llegaría a cualquier servidor MCP. No hay lista de comandos permitidos.
- **`cmd.Wait()` mientras se lee el pipe:** la documentación de `os/exec` advierte que no debe llamarse hasta terminar las lecturas.
- **`Close` no es idempotente.**

```go
case resp, ok := <-respCh:
	if !ok {
		return nil, errors.New("mcp: cliente cerrado")
	}
```

**Acciones**

- Cerrar un canal `done` en vez de los canales individuales, y que `readLoop` falle las peticiones pendientes cuando termina.
- `scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)`.
- Drenar `stderr` (`io.Copy(io.Discard, stderr)` en una goroutine, o hacia un log acotado).
- Un `sync.Mutex` para escribir en `stdin` y `atomic.Bool` para `initialized`.
- `cmd.Env = append([]string{}, spec.Env...)` y una lista de comandos permitidos, como en el tutorial de la PoC 4.
- Valorar volver al SDK oficial, que ya resuelve el protocolo y el ciclo de vida.
- Tests: `Close` durante una llamada, una línea de 100 KB y un servidor que escribe mucho en `stderr`.
- Los tests tardan 29 s porque compilan un binario por test: compilarlo una sola vez en `TestMain` o usar el truco del autoprograma.

### 5.2 Streaming del proveedor (`CompleteStream`)

- **Los argumentos de tools se reconstruyen mal.** En streaming, `function.arguments` llega en fragmentos de texto (`{"pa`, `th":"a.t`, `xt"}`) que hay que concatenar y parsear una sola vez al final. El código intenta deserializar cada fragmento como objeto y fusionar claves, ignorando los errores. Con fragmentos reales los argumentos quedan en `null`, y si el acumulado no es JSON válido pero el fragmento nuevo sí, `args[k] = v` escribe en un mapa `nil` y entra en pánico. Solo funciona con proveedores que envían los argumentos completos de una vez.
- **Si el stream se corta sin `finish_reason`,** la función termina sin error ni mensaje final.
- **Los chunks malformados** se descartan con `continue`, lo que oculta errores del proveedor a mitad de stream.
- **Los envíos a `msgCh` no escuchan a `ctx`:** si el consumidor deja de leer, la goroutine se queda bloqueada.
- **`data, _ := io.ReadAll(...)`** ignora el error (y no lo marca el linter por el `_`).

```go
type partialCall struct {
	id, name string
	args     strings.Builder
}
// ...
pc := partials[tc.Index] // map[int]*partialCall
if tc.ID != "" {
	pc.id = tc.ID
}
if tc.Function.Name != "" {
	pc.name = tc.Function.Name
}
pc.args.WriteString(tc.Function.Arguments)
```

**Acciones:** al terminar, validar con `json.Valid` y devolver un error si el acumulado no es JSON. Tests: un servidor falso que parta los argumentos en tres fragmentos, y otro que cierre la conexión a mitad.

### 5.3 Subagentes (`internal/subagent/runner.go`)

- **`Run` enmascara la causa real.** Ignora el error de `g.Wait()` y busca el primero por índice. Si la tarea 0 es lenta y la tarea 1 falla, la tarea 0 se cancela y `firstErr` queda como `context.Canceled`. Se reporta “subagent failed: context canceled” en lugar del fallo real. Hay que usar directamente el error de `Wait`, que es el primero en el tiempo.
- **`RunWithPartialResults` no es best-effort.** Devuelve `err` desde la goroutine, lo que cancela a las demás, y los “resultados parciales” son sobre todo cancelaciones. O se cambia el nombre y el comentario, o se hace que devuelva `nil` desde la goroutine y combine los errores con `errors.Join`.
- **No se recuperan pánicos,** y el mutex es innecesario porque cada goroutine escribe en su propio índice.
- **Tipos `any` en entrada y salida:** valorar genéricos (`Runner[In, Out]`).

```go
func TestRunReportsRootCause(t *testing.T) {
	boom := errors.New("boom")
	cfgs := []SubAgentConfig{
		{Name: "lenta", Fn: func(ctx context.Context, _ any) (any, error) { <-ctx.Done(); return nil, ctx.Err() }},
		{Name: "mala", Fn: func(context.Context, any) (any, error) { return nil, boom }},
	}
	if _, err := NewRunner(2).Run(context.Background(), cfgs); !errors.Is(err, boom) {
		t.Fatalf("error = %v, esperado boom", err)
	}
}
```

## 6. Medios

### 6.1 `read_file`

- Perdió protecciones de la PoC 2: no abre con `O_NONBLOCK` ni comprueba `IsRegular`, así que una tubería (FIFO) en el espacio de trabajo bloquea la tool indefinidamente, sin respetar el contexto. Tampoco valida UTF-8.
- El error de `os.Open` incluye la ruta absoluta de la máquina y llega al modelo.
- `strings.HasPrefix(rel, "..")` rechaza nombres legítimos como `..notas.txt`. Usar `rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator))`.
- Con `AllowSymlinks: true` el confinamiento queda en una comprobación léxica.

### 6.2 `csv_file` y `write_file`

- `has_header` omitido vale `false`, pero el esquema anuncia `true` por defecto. Usar `*bool`.
- El mensaje de éxito de `csv_file` imprime la ruta absoluta.
- Validar el delimitador (`"`, `\r`, `\n`) antes de `os.Create`; hoy un delimitador inválido deja el archivo truncado.
- Una celda que empieza con `=`, `+`, `-` o `@` es inyección de fórmulas al abrir el archivo en Excel.
- `write_file` acepta archivos sin extensión (como `Makefile`), lo que debilita la lista de extensiones. `csv_file` ya exige `.csv`.

### 6.3 `httpapi`

- La comprobación de `Accept` usa igualdad exacta: un navegador o `fetch` que envía `text/event-stream, */*;q=0.8` recibe un 406.
- El cliente controla el array completo de mensajes y sus roles, incluido `system`. Aceptar solo roles `user` (y `assistant` si se quiere historial) y validar su tamaño.
- Un pseudo-rol `"tool_call"` dentro de `agent.Message` contamina el dominio; modelar un tipo de evento propio.
- `NewAgent` recibe un observador y `Run` otro: no está claro cuál cuenta, así que conviene decidir uno.
- El evento `tool_call` envía al cliente los argumentos completos (incluido el `content` de `write_file`). Es aceptable si el único cliente eres tú, pero hay que decidirlo antes de exponer el servicio.
- Si el stream del modelo se corta, el cliente no sabe que la respuesta quedó incompleta.

## 7. Lint: 39 avisos (37 `errcheck`)

El plan del equipo prohibe ignorar errores. Los patrones se repiten y se arreglan rápido:

| Patrón | Dónde | Arreglo |
| --- | --- | --- |
| `defer f.Close()` en lectura | `read_file`, `csv_file`, `provider.go` | Retorno con nombre: `defer func() { if cerr := f.Close(); cerr != nil && err == nil { err = cerr } }()` |
| `json.Unmarshal` sin comprobar | `mock_tool.go`, `mcp/server.go`, `provider.go:216` | Manejar el error o eliminar el código (el de `provider.go` desaparece con el arreglo del punto 5.2) |
| `w.Write`, `fmt.Fprintf`, `Encode` en handlers | `server.go:329`, tests | `if _, err := ...; err != nil { t.Errorf(...) }` o log en producción |
| `defer client.Close()` y `os.Remove` en tests | `mcp/client_test.go`, `read_file_test.go` | `t.Cleanup` con comprobación, y `t.TempDir()` en lugar de `os.Remove` |
| `Kill`, `stdin.Close`, `<-done` en `Close` | `mcp/client.go` | Acumular con `errors.Join` |
| `S1016` | `provider.go:77` | `wireFunction(s)` en vez del literal |
| Tipo sin uso | `server.go:48` | Borrar `toolResultEvent` |

No usar `//nolint`: son hábitos de manejo de errores y no ruido.

## 8. Tests que faltan

- Agente con `read_file` real y un intento de escape: el mensaje de tool que recibe el modelo empieza con `error:` (hallazgo 4.1).
- `write_file` y `csv_file` frente a un enlace simbólico a un directorio externo (4.3).
- `fetch`: tabla de destinos internos, redirección a una dirección interna, bypass de la lista bloqueada con puerto y ejecución en paralelo bajo `-race` (4.2).
- MCP: `Close` durante una llamada, línea de 100 KB, servidor ruidoso en `stderr` y concurrencia de escrituras (5.1).
- Streaming: argumentos fragmentados y conexión cortada a mitad (5.2).
- Subagentes: la causa raíz se conserva (5.3).
- `read_file` frente a una tubería con un plazo de 2 segundos (6.1).
- `httpapi`: cabeceras `Accept` realistas y validación de roles (6.3).

## 9. Orden de trabajo sugerido

1. **Hallazgo 4.1:** el error de las tools al modelo y la fusión de los dos bucles. Es lo que más cambia la demo.
2. **Hallazgo 4.2:** `fetch` seguro, y no registrarlo junto a `read_file` sin confirmación.
3. **Hallazgo 4.3:** un `safefs` con `os.Root` para las tres tools de archivos.
4. **Hallazgo 5.1:** cliente MCP (pánico al cerrar, `stderr`, entorno), o migrar al SDK.
5. **Hallazgos 5.2 y 5.3:** streaming y subagentes.
6. **Medios y lint,** en una pasada, con `go test -race -count=5 ./...` al final.

Antes de la demo, mantener el contenido que no se controla (archivos con instrucciones, páginas web) fuera del alcance de las tools con capacidad de escritura o de salida a red.

## 10. Decisiones pendientes con el líder

- ¿Qué dominios podrá consultar `fetch`, y se exige confirmación humana para cada llamada?
- ¿Se mantiene el cliente MCP propio o se migra al SDK oficial?
- ¿Se expondrá el servicio fuera de `127.0.0.1`? En ese caso hace falta autenticación y decidir qué eventos (`tool_call`, resultados) se muestran al cliente.
- ¿Qué revisión humana de seguridad se exige antes de usar las tools de escritura y de red con un modelo real?
