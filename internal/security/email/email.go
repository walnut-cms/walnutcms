package email

import (
	"errors"
	"net/mail"
	"strings"
	"unicode/utf8"
)

const maxEmailBytes = 320

var (
	ErrEmpty       = errors.New("email is required")
	ErrInvalidUTF8 = errors.New("email must be valid UTF-8")
	ErrTooLong     = errors.New("email must be at most 320 bytes")
	ErrInvalid     = errors.New("email address is invalid")
)

// Normalize trims surrounding whitespace, validates the address, and returns
// the lowercase canonical form used for storage and lookups.
func Normalize(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ErrEmpty
	}
	if !utf8.ValidString(trimmed) {
		return "", ErrInvalidUTF8
	}
	if len(trimmed) > maxEmailBytes {
		return "", ErrTooLong
	}

	parsed, err := mail.ParseAddress(trimmed)
	if err != nil {
		return "", ErrInvalid
	}
	// Reject display-name forms ("Name <addr@example.com>") and any rewrite.
	if parsed.Address != trimmed {
		return "", ErrInvalid
	}
	if parsed.Name != "" {
		return "", ErrInvalid
	}

	at := strings.LastIndexByte(parsed.Address, '@')
	if at <= 0 || at == len(parsed.Address)-1 {
		return "", ErrInvalid
	}

	normalized := strings.ToLower(parsed.Address)
	if len(normalized) > maxEmailBytes {
		return "", ErrTooLong
	}
	return normalized, nil
}

// NormalizeErrorMessage returns a safe user-facing validation message.
func NormalizeErrorMessage(err error) string {
	switch {
	case errors.Is(err, ErrEmpty):
		return "Email is required"
	case errors.Is(err, ErrTooLong):
		return "Email must be at most 320 UTF-8 bytes"
	case errors.Is(err, ErrInvalidUTF8), errors.Is(err, ErrInvalid):
		return "A valid email address is required"
	default:
		if err == nil {
			return ""
		}
		return "A valid email address is required"
	}
}
