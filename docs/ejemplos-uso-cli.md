# Demo Harness - Casos de Uso y Ejemplos Reales

Este documento muestra ejemplos prácticos de uso del CLI del harness con diferentes herramientas y capacidades.

## Configuración Inicial

```bash
# 1. Clonar/entrar al proyecto
cd demo-harness

# 2. Configurar API key (una sola vez)
cp .env.example .env
# Editar .env con tu LLM_API_KEY, LLM_BASE_URL, LLM_MODEL

# 3. Verificar que funciona
go run ./cmd/openrouter-demo
```

## Herramientas Disponibles

| Tool | Descripción | Parámetros |
|------|-------------|------------|
| `read_file` | Leer archivos locales (solo .txt, .md, .markdown) | `path` (string) |
| `write_file` | Escribir archivos locales (solo .txt, .md, .markdown) | `path`, `content` |
| `csv_file` | **Nueva** - Leer/escribir archivos CSV | `operation` (read/write), `path`, `content` (write), `delimiter`, `has_header`, `max_rows` |
| `fetch` | Consultar APIs públicas HTTP/HTTPS | `url`, `method`, `headers`, `body` |

---

## Caso 1: Análisis y Resumen de Archivos

### Leer múltiples archivos y generar resumen

```bash
# Prompt al agente:
"Lee los archivos README.md, go.mod y docs/poc1-agent-loop.md y genera un resumen ejecutivo en formato markdown guardado en RESUMEN_EJECUTIVO.md"
```

**Resultado esperado**: El agente usa `read_file` 3 veces, luego `write_file` para crear el resumen.

---

## Caso 2: Investigación Web + Documentación Local

### Consultar API pública y combinar con docs locales

```bash
# Prompt al agente:
"Obtén la lista de modelos gratuitos disponibles en OpenRouter desde https://openrouter.ai/api/v1/models, filtra solo los que tienen ':free' en el id, y guarda el resultado como modelos-gratis.md con formato tabla markdown"
```

**Resultado esperado**: El agente usa `fetch` para la API, procesa JSON, usa `write_file` para guardar markdown.

---

## Caso 3: Generación de Documentación Técnica

### Crear docs a partir de código

```bash
# Prompt al agente:
"Lee internal/agent/loop.go y internal/agent/types.go, y genera un archivo DOCS_AGENT_LOOP.md que explique la arquitectura del bucle del agente, la interfaz Provider, y cómo funcionan las iteraciones y cancelación"
```

**Resultado esperado**: Análisis de código Go + generación de documentación técnica.

---

## Caso 4: Monitoreo de APIs Externas

### Verificar estado de servicios

```bash
# Prompt al agente:
"Verifica el estado de estos endpoints y genera un reporte en STATUS_REPORT.md:
- https://api.github.com/rate_limit
- https://httpbin.org/get
- https://openrouter.ai/api/v1/models

Incluye: status code, tiempo de respuesta, y si la respuesta es JSON válida"
```

**Resultado esperado**: Múltiples `fetch` en paralelo (si el modelo lo soporta) + reporte consolidado.

---

## Caso 5: Workflow de Desarrollo

### Leer issue → Investigar → Escribir solución → Documentar

```bash
# Prompt al agente:
"1. Lee el archivo ISSUE_TEMPLATE.md si existe
2. Busca en https://api.github.com/repos/golang/go/issues?state=open&labels=help-wanted los últimos 5 issues
3. Escribe un análisis en ANALISIS_ISSUES_GO.md con tus hallazgos"
```

---

## Caso 6: Creación de Contenido Markdown

### Generar guías, tutoriales, changelogs

```bash
# Prompt al agente:
"Genera un CHANGELOG.md basado en la estructura de conventional commits, con secciones: Added, Changed, Fixed, Removed. Usa los archivos en docs/ como referencia de qué se implementó en cada PoC"
```

---

## Caso 7: Análisis de Dependencias

### Verificar versiones y vulnerabilidades

```bash
# Prompt al agente:
"Lee go.mod y go.sum, luego consulta https://pkg.go.dev/vulncheck para verificar si hay vulnerabilidades conocidas en las dependencias. Genera reporte en VULNERABILIDADES.md"
```

---

## Caso 8: Testing y Validación

### Ejecutar tests y generar reporte

```bash
# Prompt al agente:
"Ejecuta 'go test -race -count=5 ./internal/...' y captura la salida. Luego genera un reporte TEST_REPORT.md con: paquetes testeados, tiempo total, races detectados, tests flaky"
```

> **Nota**: El agente no puede ejecutar comandos shell directamente, pero puedes pasarle la salida como contexto.

---

## Caso 9: Integración con MCP

### Usar herramientas MCP + herramientas nativas

```bash
# Prompt al agente:
"1. Conecta al servidor MCP local (si está corriendo) y lista sus tools
2. Usa fetch para obtener datos de una API pública
3. Combina ambos resultados en un archivo INTEGRACION_MCP.md"
```

---

## Caso 10: Pipeline de Datos

### Fetch → Procesar → Guardar → Leer → Verificar

```bash
# Prompt al agente:
"1. Haz fetch a https://jsonplaceholder.typicode.com/posts
2. Filtra solo posts con userId=1
3. Guarda como posts_user1.json
4. Lee el archivo guardado y verifica que tiene 10 posts
5. Genera resumen en RESUMEN_PIPELINE.md"
```

---

## Ejemplos de Prompts Compuestos

### Prompt Multi-paso con Condicionales

```
"Investiga sobre 'Go 1.23 new features':
1. Haz fetch a https://go.dev/doc/go1.23
2. Si la respuesta contiene 'iterators', crea un archivo ITERATORS_GO123.md explicando la feature
4. Si contiene 'telemetry', crea TELEMETRY_GO123.md
5. Siempre crea un RESUMEN_GO123.md general"
```

### Prompt con Validación

```
"Lee todos los archivos .md en docs/, extrae los títulos principales (líneas que empiezan con #), y genera un INDEX_DOCS.md con tabla de contenidos enlazada a cada archivo. Verifica que todos los archivos mencionados existen antes de generar el índice."
```

---

## Variables de Entorno Útiles

```bash
# Configuración estandarizada (compartida con agentd) - RECOMENDADA
export LLM_API_KEY=sk-or-v1-...
export LLM_BASE_URL=https://openrouter.ai/api/v1
export LLM_MODEL=openrouter/free

# Modelo específico (en lugar de free router)
export LLM_MODEL=meta-llama/llama-3.1-8b-instruct:free

# O usar modelo de pago si tienes créditos
export LLM_MODEL=anthropic/claude-3.5-sonnet

# Base URL alternativa (para proxies)
export LLM_BASE_URL=https://openrouter.ai/api/v1

# Compatibilidad legacy (sobreescribe LLM_*)
export OPENROUTER_API_KEY=sk-or-v1-...
export OPENROUTER_BASE_URL=https://openrouter.ai/api/v1
export OPENROUTER_MODEL=openrouter/free

# Timeout más largo para requests lentos (en fetch tool config)
```

---

## Tips y Mejores Prácticas

### 1. Especifica formatos de salida
```
"Guarda el resultado como JSON en datos.json"
"Genera markdown con tabla en reporte.md"
"Escribe solo el resumen ejecutivo en resumen.txt"
```

### 2. Encadena herramientas explícitamente
```
"Primero lee CONFIG.md, luego basándote en eso haz fetch a la API, luego escribe RESULTADO.md"
```

### 3. Manejo de errores
```
"Si el fetch falla, intenta con endpoint alternativo. Si ambos fallan, escribe ERROR.md con detalles"
```

### 4. Limita scope
```
"Solo lee archivos en docs/ y internal/agent/, no explores otros directorios"
```

### 5. Itera y refina
```
"Haz una primera versión, luego léela y mejórala agregando más detalles técnicos"
```

---

## Estructura de Archivos Generados Ejemplo

```
demo-harness/
├── .env                    # Tu config local (no commitear)
├── RESUMEN_EJECUTIVO.md    # Generado por agente
├── modelos-gratis.md       # Generado por agente
├── DOCS_AGENT_LOOP.md      # Generado por agente
├── STATUS_REPORT.md        # Generado por agente
├── ANALISIS_ISSUES_GO.md   # Generado por agente
├── CHANGELOG.md            # Generado por agente
├── VULNERABILIDADES.md     # Generado por agente
├── TEST_REPORT.md          # Generado por agente
├── INTEGRACION_MCP.md      # Generado por agente
├── RESUMEN_PIPELINE.md     # Generado por agente
├── ITERATORS_GO123.md      # Generado por agente
├── TELEMETRY_GO123.md      # Generado por agente
├── RESUMEN_GO123.md        # Generado por agente
├── INDEX_DOCS.md           # Generado por agente
└── ...                     # Más archivos generados
```

---

## Verificación Rápida

```bash
# Test rápido de todas las tools
go run ./cmd/openrouter-demo << 'EOF'
Usuario: Haz estas 3 cosas:
1. Lee README.md
2. Haz fetch a https://httpbin.org/get
3. Escribe un archivo test_output.md con "Test completado"
EOF
```

Deberías ver en la salida:
- `read_file` tool call → contenido de README
- `fetch` tool call → respuesta de httpbin
- `write_file` tool call → archivo creado
- Respuesta final del modelo confirmando

---

## Casos de uso con `csv_file` (Nueva tool)

### CSV: Exportar datos a CSV

```bash
# Prompt al agente:
"Usa csv_file para escribir un archivo usuarios.csv con estos datos: [{\"nombre\": \"Juan\", \"email\": \"juan@ejemplo.com\", \"activo\": true}, {\"nombre\": \"María\", \"email\": \"maria@ejemplo.com\", \"activo\": false}]"
```

### CSV: Leer y analizar datos

```bash
# Prompt al agente:
"Lee el archivo usuarios.csv y dime cuántos usuarios activos hay"
```

### CSV: Pipeline completo - API → CSV → Análisis

```bash
# Prompt al agente:
"1. Haz fetch a https://jsonplaceholder.typicode.com/users
2. Extrae solo: id, name, email, company.name (como 'company')
3. Usa csv_file para escribir usuarios.csv con esos datos
4. Lee el CSV y cuenta cuántos usuarios hay por dominio de email"
```

### CSV: Conversión JSON → CSV con delimitador personalizado

```bash
# Prompt al agente:
"Convierte estos datos a CSV con delimitador ';': [{\"producto\": \"Laptop\", \"precio\": 1200}, {\"producto\": \"Mouse\", \"precio\": 25}]. Guárdalo como productos.csv"
```

### CSV: Límite de filas para archivos grandes

```bash
# Prompt al agente:
"Lee el archivo grande.csv pero solo las primeras 50 filas (incluyendo header)"
```

---

## Ejemplos de Prompts Compuestos (Actualizado)

### Prompt con CSV + Fetch + Análisis

```
"Investiga y exporta datos de departamentos colombianos:
1. Haz fetch a https://api-colombia.com/api/v1/Department
2. Extrae: nombre, capital, superficie, poblacion
3. Usa csv_file para escribir departamentos_colombia.csv
4. Lee el CSV y genera reporte: total departamentos, superficie total, top 5 por población"
```

### Prompt Multi-formato

```
"Procesa datos y genera 3 formatos:
1. Haz fetch a https://api-colombia.com/api/v1/Region
2. Escribe regiones.md como markdown con tabla
3. Escribe regiones.csv como CSV con csv_file (delimitador ',', headers)
4. Verifica que ambos archivos tienen la misma cantidad de registros"
```

---

## Próximos Pasos

- [ ] Agregar tool `list_directory` para explorar estructura
- [ ] Agregar tool `glob_search` para encontrar archivos por patrón
- [ ] Agregar tool `run_command` (con sandbox) para ejecutar tests/build
- [ ] Integrar con `git` tool para commits automáticos
- [ ] Añadir streaming de tokens en CLI (actualmente solo eventos de tools)