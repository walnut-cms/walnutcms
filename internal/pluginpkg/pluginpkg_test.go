package pluginpkg

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
)

func writeZip(t *testing.T, files map[string]string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "package.cms-plugin.zip")
	out, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(out)
	for name, body := range files {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func manifestJSON(t *testing.T, entry string) string {
	t.Helper()
	data, err := json.Marshal(pluginmanifest.Manifest{
		ID:          "sidecar.test",
		Name:        "Test",
		Version:     "1.0.0",
		APIVersion:  pluginmanifest.APIVersion,
		Lifecycle:   pluginmanifest.LifecycleService,
		Entrypoints: map[string]string{pluginmanifest.CurrentPlatform(): entry},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestInspectAndExtract(t *testing.T) {
	t.Parallel()
	path := writeZip(t, map[string]string{
		"plugin.json":   manifestJSON(t, "bin/plugin"),
		"bin/plugin":    "binary",
		"assets/a.json": "{}",
	})
	inspection, err := Inspect(path)
	if err != nil {
		t.Fatalf("Inspect() error = %v", err)
	}
	sum, err := FileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	if inspection.Checksum != sum || inspection.Manifest.ID != "sidecar.test" {
		t.Fatalf("unexpected inspection: %+v", inspection)
	}

	dest := filepath.Join(t.TempDir(), "expanded")
	if err := Extract(path, dest, "bin/plugin"); err != nil {
		t.Fatalf("Extract() error = %v", err)
	}
	info, err := os.Stat(filepath.Join(dest, "bin", "plugin"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("entrypoint is not executable: %v", info.Mode())
	}
}

func TestInspectRejectsMissingEntrypoint(t *testing.T) {
	t.Parallel()
	path := writeZip(t, map[string]string{"plugin.json": manifestJSON(t, "bin/plugin")})
	if _, err := Inspect(path); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Inspect() error = %v, want ErrInvalid", err)
	}
}

func TestInspectRejectsTraversal(t *testing.T) {
	t.Parallel()
	path := writeZip(t, map[string]string{
		"plugin.json":   manifestJSON(t, "bin/plugin"),
		"bin/plugin":    "binary",
		"../escape.txt": "x",
	})
	if _, err := Inspect(path); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Inspect() error = %v, want ErrInvalid", err)
	}
}

func TestExtractRejectsTooManyEntries(t *testing.T) {
	t.Parallel()
	files := map[string]string{"plugin.json": manifestJSON(t, "bin/plugin"), "bin/plugin": "x"}
	for i := 0; i <= maxEntries; i++ {
		files[fmt.Sprintf("files/%04d", i)] = "x"
	}
	path := writeZip(t, files)
	err := Extract(path, filepath.Join(t.TempDir(), "expanded"), "bin/plugin")
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("Extract() error = %v, want ErrInvalid", err)
	}
}
