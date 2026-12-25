package pluginrunner

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestRunLogStaysWithinTwoFiles(t *testing.T) {
	dir := t.TempDir()
	const maxBytes = 64
	log, err := openRunLog("noisy", dir, maxBytes)
	if err != nil {
		t.Fatalf("open plugin log: %v", err)
	}

	line := []byte("0123456789abcdef\n")
	for range 20 {
		n, err := log.Write(line)
		if err != nil || n != len(line) {
			t.Fatalf("write returned %d, %v; want %d, nil", n, err, len(line))
		}
	}
	if err := log.Close(); err != nil {
		t.Fatalf("close plugin log: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read log dir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected plugin.log and plugin.log.1, found %d files", len(entries))
	}
	for _, name := range []string{runLogName, runLogName + ".1"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Size() == 0 || info.Size() > maxBytes {
			t.Fatalf("%s is %d bytes; want 1..%d", name, info.Size(), maxBytes)
		}
	}
}

func TestRunLogKeepsNewestBytesOfOversizedWrite(t *testing.T) {
	dir := t.TempDir()
	log, err := openRunLog("noisy", dir, 8)
	if err != nil {
		t.Fatalf("open plugin log: %v", err)
	}
	payload := []byte("discarded-then-KEEPLAST")
	if n, err := log.Write(payload); err != nil || n != len(payload) {
		t.Fatalf("write returned %d, %v; want %d, nil", n, err, len(payload))
	}
	if err := log.Close(); err != nil {
		t.Fatalf("close plugin log: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dir, runLogName))
	if err != nil {
		t.Fatalf("read plugin log: %v", err)
	}
	if !bytes.Equal(got, []byte("KEEPLAST")) {
		t.Fatalf("plugin log = %q; want %q", got, "KEEPLAST")
	}
}

func TestRunLogResumesExistingFileSize(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, runLogName), []byte("previous run\n"), 0o644); err != nil {
		t.Fatalf("seed plugin log: %v", err)
	}
	log, err := openRunLog("noisy", dir, 16)
	if err != nil {
		t.Fatalf("open plugin log: %v", err)
	}
	if _, err := log.Write([]byte("next run\n")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("close plugin log: %v", err)
	}
	rotated, err := os.ReadFile(filepath.Join(dir, runLogName+".1"))
	if err != nil || string(rotated) != "previous run\n" {
		t.Fatalf("expected the previous run's output to rotate, got %q, %v", rotated, err)
	}
}
