// Package logging configures the process-wide structured logger.
//
// All server code logs through log/slog. Setup installs the handler as the
// slog default and routes the standard library log package through it, so
// output from dependencies that still use log.Printf is structured too.
package logging

import (
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
	"strings"
)

type Format string

const (
	// FormatJSON writes one JSON object per line, for log collectors.
	FormatJSON Format = "json"
	// FormatText writes logfmt-style key=value lines, for terminals.
	FormatText Format = "text"
)

type Options struct {
	Level  slog.Level
	Format Format
}

func ParseLevel(raw string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return slog.LevelDebug, nil
	case "", "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return slog.LevelInfo, fmt.Errorf("LOG_LEVEL must be debug, info, warn, or error")
	}
}

// ParseFormat accepts json or text. An empty value selects JSON in production
// and text elsewhere.
func ParseFormat(raw string, env string) (Format, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		if env == "production" {
			return FormatJSON, nil
		}
		return FormatText, nil
	case string(FormatJSON):
		return FormatJSON, nil
	case string(FormatText):
		return FormatText, nil
	default:
		return FormatText, fmt.Errorf("LOG_FORMAT must be json or text")
	}
}

// OptionsFromEnvironment reads LOG_LEVEL, LOG_FORMAT, and ENV from the process
// environment for the logger used before configuration loads. Invalid values
// fall back to defaults here; config.Load rejects them with a clear error.
func OptionsFromEnvironment() Options {
	level, _ := ParseLevel(os.Getenv("LOG_LEVEL"))
	format, _ := ParseFormat(os.Getenv("LOG_FORMAT"), strings.ToLower(strings.TrimSpace(os.Getenv("ENV"))))
	return Options{Level: level, Format: format}
}

func Setup(options Options) *slog.Logger {
	return SetupWriter(os.Stderr, options)
}

func SetupWriter(w io.Writer, options Options) *slog.Logger {
	handlerOptions := &slog.HandlerOptions{Level: options.Level}
	var handler slog.Handler
	if options.Format == FormatJSON {
		handler = slog.NewJSONHandler(w, handlerOptions)
	} else {
		handler = slog.NewTextHandler(w, handlerOptions)
	}
	logger := slog.New(handler)
	slog.SetDefault(logger)
	// slog.SetDefault already bridges the log package; keep its flags empty
	// so bridged lines do not carry a second timestamp.
	log.SetFlags(0)
	return logger
}

// Fatal logs msg at error level with args and exits with status 1. It is for
// unrecoverable startup failures in main packages only.
func Fatal(msg string, args ...any) {
	slog.Error(msg, args...)
	os.Exit(1)
}
