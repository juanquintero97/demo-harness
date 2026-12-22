# Guía de pruebas de concepto: arnés de agente en Go

Preparada el 11 de diciembre de 2026, a partir del plan maestro del equipo (harness engineering en Go con Cline).

## 1. Propósito

Esta guía organiza el trabajo en cinco pruebas de concepto (PoC) y una sexta con modelo real. Cada PoC enseña el Go que necesita justo cuando lo necesita, en lugar de estudiar los temas por separado. Siguen el orden del plan maestro: primero el bucle del agente, luego herramientas seguras, subagentes en paralelo, MCP y, por último, un microservicio con streaming.

El objetivo no es producir código de producción, sino responder preguntas concretas: ¿es viable esta pieza?, ¿qué riesgos aparecen?, ¿cuánto esfuerzo real implica?

## 2. Estado de partida

- Go instalado y verificado en el equipo de trabajo, con `go test -race`, `go vet` y `golangci-lint` funcionando.
- Fork de `byo-coding-agent` clonado, compilando y con sus tests en verde.
- Laboratorio del Día 1 completado (CLI de práctica con lógica en `internal/` y punto de entrada en `cmd/`).
- ✅ API key configurada y validada - PoC 6 completada con modelo real (OpenRouter Free Model Router)

## 3. Reglas comunes a todas las PoC

- **Tiempo acotado:** de 1 a 2 días por PoC. Si se alarga, se recorta el alcance, no la calidad.
- **Compuertas de calidad:** `go test -race ./...`, `go vet ./...` y `golangci-lint run` sin avisos en el código propio.
- **Un repositorio de práctica propio** (por ejemplo `go-sandbox`), separado del fork, y una rama por PoC con el nombre `feat/poc-<tema>`.
- **Mock primero, modelo real después.** Todas las PoC pueden desarrollarse con un proveedor falso, así que la API key no bloquea el avance.
- **Errores siempre manejados:** nada de ignorar errores con `_`. Se envuelven con `%w` y se propagan con contexto.
- **README por PoC** con cuatro secciones: qué se probó, qué se aprendió, qué quedó pendiente y cómo ejecutarlo.
- **Revisión humana del código generado por IA.** Cada línea que produzca Cline u otra herramienta se lee y se entiende antes de aceptarla, sobre todo el manejo de errores y la concurrencia.

## 4. Vista general

| PoC | Tema | Duración estimada | Necesita API key | Estado |
| --- | --- | --- | --- | --- |
| 1 | Bucle del agente con proveedor falso | 1 a 2 días | No | ✅ Completada |
| 2 | Tool segura para leer archivos | 1 día | No | ✅ Completada |
| 3 | Subagentes en paralelo | 1 a 2 días | No | ✅ Completada |
| 4 | Cliente MCP | 1 a 2 días | No | ✅ Completada |
| 5 | Microservicio con streaming (SSE) | 1 a 2 días | No | ✅ Completada |
| 6 | Integración con modelo real y Cline | 1 día | Sí | ✅ Completada |

Orden recomendado: la PoC 1 primero, porque las demás se apoyan en ella. Las PoC 2 a 5 pueden repartirse entre integrantes del equipo una vez terminada la 1.

## 5. PoC 1: Bucle del agente con proveedor falso

**Objetivo.** Construir el corazón de un agente: una interfaz de proveedor, un mock que devuelve respuestas programadas y un bucle que repite "pedir al modelo, ejecutar tool, devolver el resultado" hasta terminar.

**Entregable.** Un paquete `internal/agent` con su interfaz, el mock y un test que ejecuta una conversación completa de varios turnos.

**Conceptos de Go que necesitas**

- Interfaces implícitas: quién define la interfaz (el consumidor) y por qué debe ser pequeña.
- Structs y métodos, y cuándo usar receptor por valor o por puntero.
- Errores: `errors.Is`, `errors.As` y envoltura con `%w`.
- `context.Context`: cancelación y plazos, siempre como primer parámetro.
- Tests de tabla y subtests con `t.Run`.

**Pasos sugeridos**

1. Define los tipos del dominio: mensaje (rol y contenido), llamada a tool y resultado de tool.
2. Define la interfaz del proveedor con un único método que reciba el contexto y el historial y devuelva la respuesta del modelo.
3. Escribe un mock que reproduzca una lista de respuestas predefinidas, incluida una que pida usar una tool.
4. Implementa el bucle con un límite máximo de iteraciones y cancelación por contexto.
5. Escribe tests para el caso normal, el límite de iteraciones, un error del proveedor y la cancelación.

**Terminado cuando**

- Un test ejecuta el bucle completo con el mock y verifica la secuencia de mensajes.
- El límite de iteraciones evita bucles infinitos y está probado.
- Las compuertas de calidad pasan.

**Referencias**

- Paquetes `internal/agent` y `internal/provider` y el ejemplo `examples/minimal` del repositorio base.
- Tour de Go y Effective Go (go.dev).
- Blog oficial de Go: "Working with Errors in Go 1.13" y "Go Concurrency Patterns: Context".

**Riesgos**

- Interfaces demasiado grandes que dificultan los mocks.
- Olvidar el límite de iteraciones y dejar un bucle sin fin.

## 6. PoC 2: Tool segura para leer archivos

**Objetivo.** Implementar una tool `read_file` que solo pueda leer dentro de un directorio permitido, y demostrar con tests que no se puede escapar de él.

**Entregable.** Un paquete de tools con `read_file`, un registro de tools sencillo y una batería de tests con casos maliciosos.

**Conceptos de Go que necesitas**

- Los paquetes `os` y `path/filepath`: limpieza de rutas con `filepath.Clean` y cálculo de rutas relativas.
- El ataque de recorrido de rutas (path traversal): entradas como `../../etc/passwd`, rutas absolutas y enlaces simbólicos.
- `os.Root`, disponible desde Go 1.24, que ofrece acceso a archivos confinado a un directorio. Compara ese enfoque con validar la ruta a mano.
- Límites de tamaño al leer, para no cargar archivos enormes en memoria.
- Tests de tabla con entradas hostiles.

**Pasos sugeridos**

1. Define la interfaz de una tool: nombre, descripción, esquema de parámetros y método de ejecución.
2. Crea un registro que permita buscar una tool por nombre.
3. Implementa `read_file` confinada a un directorio base.
4. Añade un límite de bytes y un error claro cuando se excede.
5. Escribe tests con rutas normales, rutas con `..`, rutas absolutas, enlaces simbólicos que apuntan fuera y archivos inexistentes.

**Terminado cuando**

- Todos los intentos de escapar del directorio fallan, y los tests lo demuestran.
- Los errores devueltos no filtran rutas internas innecesarias.
- Las compuertas de calidad pasan.

**Riesgos**

- Esta PoC toca seguridad: se recomienda que otra persona del equipo revise los casos de prueba antes de darla por cerrada.
- Validar solo con `strings.HasPrefix` sobre la ruta suele ser insuficiente; conviene entender por qué.

## 7. PoC 3: Subagentes en paralelo

**Objetivo.** Lanzar N subagentes falsos de forma concurrente, recoger sus resultados y cancelar a todos si uno falla.

**Entregable.** Un paquete que ejecuta tareas en paralelo con concurrencia limitada, cancelación y agregación de resultados, con tests que pasan bajo `-race`.

**Conceptos de Go que necesitas**

- Goroutines y por qué no se lanzan sin control de su ciclo de vida.
- Canales y cuándo conviene usarlos frente a otras opciones.
- `sync.WaitGroup` y `golang.org/x/sync/errgroup`, incluido `errgroup.WithContext` y `SetLimit`.
- Propagación de la cancelación con `context`.
- La variable del bucle en Go moderno: desde Go 1.22 cada iteración tiene su propia copia, pero conviene saber por qué importaba antes.
- El detector de carreras (`-race`) y cómo interpretar su salida.

**Pasos sugeridos**

1. Define qué es un subagente en esta PoC: una función que recibe contexto y entrada y devuelve resultado o error.
2. Ejecuta tres subagentes que terminan bien y recoge los resultados en orden estable.
3. Haz que uno falle y comprueba que los demás reciben la cancelación.
4. Limita la concurrencia a un máximo configurable.
5. Escribe tests deterministas, sin depender de pausas con `time.Sleep` más allá de lo imprescindible.

**Terminado cuando**

- Los tests pasan con `go test -race` repetido varias veces (por ejemplo `-count=20`).
- Hay un test que demuestra la cancelación en cascada.
- No quedan goroutines huérfanas al terminar.

**Referencias**

- Charlas de Rob Pike: "Concurrency Is Not Parallelism" y "Go Concurrency Patterns".
- Blog oficial de Go: "Go Concurrency Patterns: Pipelines and cancellation".
- Paquete `internal/subagent` del repositorio base, como punto de comparación.

**Riesgos**

- Resultados que dependen del orden de ejecución y hacen los tests inestables.
- Fugas de goroutines por canales que nadie lee.

## 8. PoC 4: Cliente MCP

**Objetivo.** Conectar con un servidor MCP sencillo, listar sus tools y llamar a una de ellas desde código Go.

**Entregable.** Un paquete cliente que arranca o se conecta a un servidor MCP, lista sus tools y ejecuta una, con manejo de errores y cierre limpio.

**Conceptos de Go que necesitas**

- El protocolo MCP: capacidades, listado de tools y llamadas (modelcontextprotocol.io) y el SDK oficial de Go.
- `os/exec` para lanzar un servidor local como proceso hijo y comunicarse por entrada y salida estándar.
- Ciclo de vida de procesos: iniciar, esperar, terminar y limpiar sin dejar procesos huérfanos.
- Serialización con `encoding/json` y tags en structs.
- Contextos con plazo para no quedar bloqueado esperando a un servidor que no responde.

**Pasos sugeridos**

1. Lee la especificación y los ejemplos del SDK oficial para entender el flujo de inicialización.
2. Elige un servidor MCP sencillo y local para pruebas.
3. Conecta, lista las tools y muestra sus nombres y descripciones.
4. Llama a una tool con argumentos y procesa la respuesta.
5. Maneja los fallos: el servidor no arranca, no responde o devuelve un error.

**Terminado cuando**

- Tu código lista y llama a una tool real del servidor.
- Si el servidor falla o no responde, el cliente termina con un error claro y sin dejar procesos vivos.
- Las compuertas de calidad pasan.

**Riesgos**

- Esta PoC toca seguridad: ejecutar procesos externos implica decidir qué comandos se permiten y con qué entorno. Conviene acordarlo con el líder antes de ejecutar servidores de terceros.
- El SDK y la especificación evolucionan; fija versiones y revisa la documentación vigente antes de empezar.

## 9. PoC 5: Microservicio con streaming

**Objetivo.** Exponer el agente (con el mock) mediante un endpoint HTTP que reciba un prompt y devuelva la respuesta en partes con Server-Sent Events (SSE).

**Entregable.** Un servicio con un endpoint de chat por SSE, logs estructurados, apagado ordenado y tests del handler.

**Conceptos de Go que necesitas**

- `net/http`: handlers, `ServeMux` con patrones por método y ruta, y el servidor con tiempos de espera configurados.
- `http.Flusher` o `http.ResponseController` para enviar datos sin esperar al final de la respuesta.
- El formato de SSE: cabecera `text/event-stream` y eventos separados por líneas en blanco.
- Detección de cliente desconectado mediante el contexto de la petición.
- `log/slog` para logs estructurados en JSON.
- Apagado ordenado con `signal.NotifyContext` y `Server.Shutdown`.
- Pruebas con `net/http/httptest`.

**Pasos sugeridos**

1. Crea un servidor con un endpoint de salud y uno de chat.
2. En el de chat, ejecuta el bucle de la PoC 1 y emite cada fragmento como un evento.
3. Cancela el trabajo cuando el cliente se desconecte.
4. Añade logs con identificador de petición.
5. Implementa el apagado ordenado y pruébalo.
6. Verifica con `curl -N` que la respuesta llega por partes.

**Terminado cuando**

- Un `curl` muestra los eventos llegando de forma incremental.
- Cerrar el cliente cancela el trabajo en el servidor.
- Hay tests del handler con `httptest` y las compuertas de calidad pasan.

**Riesgos**

- Servidores sin tiempos de espera, vulnerables a conexiones lentas.
- Buffers intermedios (proxies) que rompen el streaming en entornos reales.

## 10. PoC 6: Integración con modelo real y Cline

**Objetivo.** Sustituir el mock de la PoC 1 por un proveedor real y configurar Cline según el plan, con un modelo de razonamiento para Plan Mode y uno económico para Act Mode.

**Requisitos previos.** La API key corporativa y la confirmación del líder sobre la política de datos (retención cero).

**Conceptos que necesitas**

- Configuración de Cline y de los modos Plan y Act (docs.cline.bot).
- Las reglas del proyecto en `.clinerules/` y `AGENTS.md`, cuando el repositorio base del proyecto esté listo.
- Manejo seguro de la llave: variable de entorno, nunca en el código ni en el repositorio, y archivo `.gitignore` revisado.
- Un cliente HTTP con tiempos de espera, reintentos acotados y manejo de límites de uso.

**Terminado cuando**

- El bucle de la PoC 1 funciona con el proveedor real sin cambiar el código del bucle, solo la implementación de la interfaz. Esa es la prueba de que el diseño por interfaces valió la pena.
- La llave no aparece en el historial de Git.

**Implementación realizada:**
- Proveedor `openaicompat.Provider` genérico compatible con OpenAI-compatible (OpenRouter, LiteLLM proxy)
- Tipo `Secret` que implementa `fmt.Stringer`, `slog.LogValuer`, `encoding.TextMarshaler`, `json.Marshaler` para redactar la API key en todas las salidas
- Function Calling/Tools: pasa definiciones JSON Schema, modelo ejecuta tools
- Streaming SSE para PoC 5 via `CompleteStream`
- Reintentos robustos: backoff exponencial + jitter + `Retry-After`, solo en 429/5xx/errores de red
- Variables estandarizadas `LLM_*` compartidas entre `agentd` y `openrouter-demo` (legacy `OPENROUTER_*` compatible)
- Selector `PROVIDER=scripted|openai` alterna mock/real sin cambios de código
- Tests unitarios completos con `httptest` (12 tests: protocolo, reintentos, cancelación, key leak)

## 11. Seguimiento del avance

Usa esta lista y actualízala al cerrar cada PoC.

- PoC 1: bucle del agente con mock. Estado: ✅ **Completada** (incluye ToolMessage para errores visibles al modelo)
- PoC 2: tool segura de lectura de archivos. Estado: ✅ **Completada** (read_file, write_file, csv_file, fetch con fsutils.resolveWithinBase)
- PoC 3: subagentes en paralelo. Estado: ✅ **Completada** (Run devuelve causa real del error)
- PoC 4: cliente MCP. Estado: ✅ **Completada** (stderr drain, buffers 4MB, close idempotente)
- PoC 5: microservicio con SSE. Estado: ✅ **Completada** (DTOs públicos, ResponseController, Unwrap middleware)
- PoC 6: modelo real y Cline. Estado: ✅ **Completada** (openaicompat.Provider, Secret type, streaming, LLM_* vars estandarizadas)

## 12. Riesgos generales

- **Velocidad sin tests:** las PoC sin pruebas se vuelven imposibles de refactorizar y no demuestran nada.
- **Código generado sin entender:** funciona en la demo y falla en producción.
- **Seguridad:** las PoC 2 y 4 requieren revisión de otra persona.
- **Dependencias que cambian:** el SDK de MCP y las herramientas de IA evolucionan rápido; fija versiones y anótalas.
- **Alcance difuso:** la prioridad de las PoC no está definida por el líder, así que conviene documentar las decisiones tomadas y compartir los README al cerrar cada una.

## 13. Recursos

**Documentación oficial**

- go.dev: Tour de Go, Effective Go, tutoriales y documentación de la biblioteca estándar.
- Blog de Go: errores, contextos, concurrencia, `slog`.
- modelcontextprotocol.io: especificación y SDK de Go.
- docs.cline.bot: modos, reglas y configuración de proveedores.

**Vídeos**

- Rob Pike: "Concurrency Is Not Parallelism" y "Go Concurrency Patterns".
- El vídeo de referencia incluido en el plan maestro, junto con la guía byoharness.dev/es.
- Charlas de GopherCon sobre concurrencia, pruebas y diseño de APIs.

**Lecturas de apoyo**

- Learn Go with Tests (quii.gitbook.io/learn-go-with-tests).
- Go Code Review Comments y la guía de estilo de Uber para Go.
- "Standard Package Layout" de Ben Johnson.

Conviene verificar que los enlaces y títulos siguen vigentes antes de usarlos, porque algunos recursos cambian de ubicación con el tiempo.
