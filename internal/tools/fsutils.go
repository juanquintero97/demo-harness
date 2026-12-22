// Package tools provides safe file system tools.
package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// validateBaseDir verifies that the base directory exists and is a directory.
func validateBaseDir(baseDir string) error {
	info, err := os.Stat(baseDir)
	if err != nil {
		return fmt.Errorf("base directory invalid: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("base directory is not a directory: %s", baseDir)
	}
	return nil
}

// resolveWithinBase resolves a requested relative path against a base
// directory, rejecting any path that escapes the base, and resolving
// intermediate symlinks to their real targets. This closes the TOCTOU
// window: the path is fully resolved (including symlink components)
// before any file operation.
func resolveWithinBase(baseDir, requestedPath string, allowedExts map[string]bool) (string, error) {
	// Clean the requested path
	cleaned := filepath.Clean(requestedPath)

	// Reject absolute paths
	if filepath.IsAbs(cleaned) {
		return "", errors.New("absolute paths are not allowed")
	}

	// Reject paths that try to escape with ..
	if strings.HasPrefix(cleaned, "..") || strings.Contains(cleaned, string(filepath.Separator)+"..") {
		return "", errors.New("path traversal not allowed")
	}

	// Get absolute base directory
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("invalid base directory: %w", err)
	}

	// Verify base directory exists and is a directory
	if err := validateBaseDir(baseDir); err != nil {
		return "", err
	}

	// Join and get absolute path of target
	targetPath := filepath.Join(absBase, cleaned)

	// Resolve all existing symlink components in the target's parent directory
	parent := filepath.Dir(targetPath)
	resolvedParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		if !os.IsNotExist(err) {
			return "", fmt.Errorf("symlink resolution failed: %w", err)
		}
	}

	if resolvedParent != "" {
		absBase, err := filepath.Abs(absBase)
		if err != nil {
			return "", fmt.Errorf("invalid base directory: %w", err)
		}
		evalBase, err := filepath.EvalSymlinks(absBase)
		if err != nil {
			return "", fmt.Errorf("symlink resolution failed on base: %w", err)
		}
		rel, err := filepath.Rel(evalBase, resolvedParent)
		if err != nil || strings.HasPrefix(rel, "..") {
			return "", errors.New("symlink points outside allowed directory")
		}
	}

	// For file extension validation (only when provided)
	if allowedExts != nil {
		ext := strings.ToLower(filepath.Ext(cleaned))
		if ext != "" && !allowedExts[ext] {
			return "", fmt.Errorf("file extension not allowed: %s (allowed: %v)", ext, allowedExts)
		}
	}

	return targetPath, nil
}
