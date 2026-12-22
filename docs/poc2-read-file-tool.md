# PoC 2: Tool segura para leer archivos

## Qué se probó

Se implementó una tool `read_file` con seguridad por capas:
- **Confinamiento a directorio base**: Solo permite leer dentro del directorio configurado
- **Validación de rutas**: Rechaza rutas absolutas, `..`, traversal con separadores
- **Control de symlinks**: Por defecto no sigue enlaces simbólicos; opcionalmente permite los internos
- **Límite de tamaño**: Lectura con `io.LimitReader` para evitar archivos enormes en memoria
- **Cancelación por contexto**: Respeta `context.Context` en cada operación

## Qué se aprendió

1. **`filepath.Clean` + `filepath.Abs` + `filepath.Rel`**: La combinación correcta para validar confinamiento. `strings.HasPrefix` solo NO es suficiente (fallos en macOS con `/var` -> `/private/var`).

2. **`filepath.EvalSymlinks` en base Y target**: En macOS, el directorio temporal puede ser `/var/folders/...` que es symlink a `/private/var/folders/...`. Hay que evaluar AMBOS lados antes de comparar.

3. **`os.Root` (Go 1.24+)**: Alternativa moderna que hace el confinamiento a nivel OS. Comparado: validación manual da más control y funciona en Go < 1.24.

4. **Tests de tabla con casos maliciosos**: 13 tests cubren: archivos normales, anidados, traversal (`../`, `..\`, combinados), rutas absolutas, symlinks internos/externos, archivos inexistentes, vacíos, límite de tamaño, JSON inválido, cancelación.

5. **Errores informativos sin filtrar rutas internas**: Los errores dicen qué falló sin exponer estructura del filesystem.

## Qué quedó pendiente

- [x] Tool `write_file` con mismas garantías de seguridad (implementada con escritura atómica)
- [x] Tool `csv_file` para lectura/escritura CSV con delimitador configurable
- [ ] Tool `list_directory` 
- [ ] Tool `glob_search`
- [ ] Integración con `os.Root` cuando Go 1.24 sea requisito mínimo
- [ ] Tests de fuzzing para validación de rutas

## Mejoras de seguridad implementadas (post-PoC 2)

- **Nuevo `fsutils.resolveWithinBase()`**: Resolución de paths unificada para `write_file` y `csv_file` que resuelve symlinks en componentes intermedios del padre y valida extensiones permitidas
- **Escritura atómica en `write_file`**: Escribe a archivo temporal + `os.Rename` para evitar escrituras parciales
- **`read_file` no bloqueante**: Usa `O_NONBLOCK` para evitar bloqueos en FIFOs/sockets
- **Validación de delimitador en `csv_file`**: Rechaza espacios y caracteres de control

## Cómo ejecutarlo

```bash
# Tests con detector de carreras
go test -race -v ./internal/tools/...

# Tests repetidos para detectar flakiness
go test -race -count=20 ./internal/tools/...

# Linter
golangci-lint run ./internal/tools/...
```

## Estructura de archivos

```
internal/tools/
├── read_file.go       # ToolDefinition, ToolRegistry, readFileExecutor, configuración
├── read_file_test.go  # 13 tests de seguridad y funcionalidad
├── write_file.go      # ToolDefinition, writeFileExecutor con escritura atómica
├── write_file_test.go # Tests de seguridad (symlink outside denied, overwrite, etc.)
├── csv_file.go        # ToolDefinition, csvFileExecutor (read/write CSV)
├── csv_file_test.go   # Tests de seguridad y funcionalidad CSV
├── fetch.go           # fetchExecutor con protección SSRF
├── fetch_test.go      # Tests fetch (SSRF, redirect, domain allow/block)
└── fsutils.go         # NUEVO: resolveWithinBase() + validateBaseDir()
```