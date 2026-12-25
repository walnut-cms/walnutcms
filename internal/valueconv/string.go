// Package valueconv converts decoded configuration values at API boundaries.
package valueconv

import (
	"fmt"
	"strings"
)

// String renders a value, treating an absent configuration value as empty.
func String(value any) string {
	if value == nil {
		return ""
	}
	if text, ok := value.(string); ok {
		return text
	}
	return fmt.Sprint(value)
}

// OptionalString trims value and returns nil when nothing remains, so blank
// input is stored as NULL rather than an empty string.
func OptionalString(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}

// StorableText makes untrusted text safe to store in PostgreSQL: text and
// jsonb columns reject NUL characters, and text rejects invalid UTF-8. One
// bad byte from a plugin must not fail the write that carries it.
func StorableText(value string) string {
	if strings.IndexByte(value, 0) >= 0 {
		value = strings.ReplaceAll(value, "\x00", "")
	}
	return strings.ToValidUTF8(value, "�")
}

// StorableJSON applies StorableText to every string in a decoded JSON
// value, object keys included.
func StorableJSON(value any) any {
	switch typed := value.(type) {
	case string:
		return StorableText(typed)
	case map[string]any:
		clean := make(map[string]any, len(typed))
		for key, item := range typed {
			clean[StorableText(key)] = StorableJSON(item)
		}
		return clean
	case []any:
		clean := make([]any, len(typed))
		for i, item := range typed {
			clean[i] = StorableJSON(item)
		}
		return clean
	default:
		return value
	}
}
