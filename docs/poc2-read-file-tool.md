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

- [ ] Tool `write_file` con mismas garantías de seguridad
- [ ] Tool `list_directory` 
- [ ] Tool `glob_search`
- [ ] Integración con `os.Root` cuando Go 1.24 sea requisito mínimo
- [ ] Tests de fuzzing para validación de rutas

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
```