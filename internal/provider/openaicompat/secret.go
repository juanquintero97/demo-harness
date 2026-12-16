// Package openaicompat provides an OpenAI-compatible provider implementation.
package openaicompat

import (
	"encoding/json"
	"log/slog"
)

// Secret is a string value that never appears in logs, errors, JSON, or formatting.
// It implements fmt.Stringer, slog.LogValuer, and encoding.TextMarshaler to redact
// the value in all common output paths.
type Secret string

// String implements fmt.Stringer - used by fmt.Printf("%s", secret)
func (Secret) String() string {
	return "[redacted]"
}

// LogValue implements slog.LogValuer - used by slog.Info("key", secret)
func (Secret) LogValue() slog.Value {
	return slog.StringValue("[redacted]")
}

// MarshalText implements encoding.TextMarshaler - used by encoding/json and encoding/text
func (Secret) MarshalText() ([]byte, error) {
	return []byte("[redacted]"), nil
}

// UnmarshalText implements encoding.TextUnmarshaler for loading from config
func (s *Secret) UnmarshalText(text []byte) error {
	*s = Secret(text)
	return nil
}

// MarshalJSON implements json.Marshaler explicitly for JSON encoding
func (Secret) MarshalJSON() ([]byte, error) {
	return json.Marshal("[redacted]")
}