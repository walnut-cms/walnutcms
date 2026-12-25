package logging

import (
	"bytes"
	"encoding/json"
	"log"
	"log/slog"
	"strings"
	"testing"
)

func TestParseFormatDefaultsByEnvironment(t *testing.T) {
	if format, err := ParseFormat("", "production"); err != nil || format != FormatJSON {
		t.Fatalf("production default = %v, %v", format, err)
	}
	if format, err := ParseFormat("", "development"); err != nil || format != FormatText {
		t.Fatalf("development default = %v, %v", format, err)
	}
	if _, err := ParseFormat("xml", "production"); err == nil {
		t.Fatal("unknown format accepted")
	}
}

func TestParseLevel(t *testing.T) {
	for raw, want := range map[string]slog.Level{"": slog.LevelInfo, "DEBUG": slog.LevelDebug, "warn": slog.LevelWarn, "error": slog.LevelError} {
		if got, err := ParseLevel(raw); err != nil || got != want {
			t.Fatalf("ParseLevel(%q) = %v, %v", raw, got, err)
		}
	}
	if _, err := ParseLevel("verbose"); err == nil {
		t.Fatal("unknown level accepted")
	}
}

func TestSetupWriterEmitsJSONAndBridgesStdlibLog(t *testing.T) {
	previous := slog.Default()
	defer slog.SetDefault(previous)

	var out bytes.Buffer
	SetupWriter(&out, Options{Level: slog.LevelInfo, Format: FormatJSON})

	slog.Debug("hidden")
	slog.Info("plugin started", "plugin_id", "email.aws_ses")
	log.Print("legacy line")

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want 2: %q", len(lines), out.String())
	}
	var first map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &first); err != nil {
		t.Fatal(err)
	}
	if first["msg"] != "plugin started" || first["plugin_id"] != "email.aws_ses" {
		t.Fatalf("unexpected record: %v", first)
	}
	if !strings.Contains(lines[1], `"msg":"legacy line"`) {
		t.Fatalf("stdlib log line was not bridged: %s", lines[1])
	}
}
