package pluginmanifest

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func validManifest() Manifest {
	return Manifest{
		ID:          "sidecar.ghost-migration",
		Name:        "Ghost Migrator",
		Version:     "1.0.0",
		APIVersion:  APIVersion,
		Lifecycle:   LifecycleJob,
		Permissions: []string{PermissionMediaImport, PermissionContentImport},
		Entrypoints: map[string]string{"linux-amd64": "bin/ghost-migrator"},
		ImportJob: &ImportJobSpec{
			Kind:        "ghost_import",
			Title:       "Ghost import",
			Description: "Import Ghost",
			File:        ImportFileSpec{Field: "ghost_export", Label: "Ghost export"},
			Options:     []ImportOptionSpec{{Key: "media_base_url", Type: "url", Label: "Media base URL"}},
		},
	}
}

func TestNormalizeAppliesDefaultsAndOrdersPermissions(t *testing.T) {
	t.Parallel()
	manifest, err := Normalize(validManifest())
	if err != nil {
		t.Fatalf("valid manifest rejected: %v", err)
	}
	if manifest.Kind != "sidecar" {
		t.Fatalf("kind = %q, want sidecar", manifest.Kind)
	}
	if manifest.Resources.MemoryMB != DefaultMemoryMB || manifest.Resources.TimeoutMinutes != DefaultTimeoutMinutes {
		t.Fatalf("resources defaults not applied: %+v", manifest.Resources)
	}
	want := []string{PermissionContentImport, PermissionMediaImport}
	if !slices.Equal(manifest.Permissions, want) {
		t.Fatalf("permissions = %v, want registry order %v", manifest.Permissions, want)
	}
}

func TestNormalizeRejectsUnsafeManifests(t *testing.T) {
	t.Parallel()
	cases := map[string]func(*Manifest){
		"unknown permission":      func(m *Manifest) { m.Permissions = append(m.Permissions, "database:read") },
		"wrong api version":       func(m *Manifest) { m.APIVersion = "plugin.v0" },
		"bad lifecycle":           func(m *Manifest) { m.Lifecycle = "daemon" },
		"entrypoint traversal":    func(m *Manifest) { m.Entrypoints["linux-amd64"] = "../../bin/sh" },
		"absolute entrypoint":     func(m *Manifest) { m.Entrypoints["linux-amd64"] = "/bin/sh" },
		"unknown platform":        func(m *Manifest) { m.Entrypoints = map[string]string{"plan9-386": "bin/x"} },
		"reserved env":            func(m *Manifest) { m.Env = map[string]string{"HTTPS_PROXY": "http://evil"} },
		"cms env prefix":          func(m *Manifest) { m.Env = map[string]string{"CMS_TOKEN": "x"} },
		"memory too high":         func(m *Manifest) { m.Resources.MemoryMB = MaxMemoryMB + 1 },
		"job without import":      func(m *Manifest) { m.ImportJob = nil },
		"import without perm":     func(m *Manifest) { m.Permissions = []string{PermissionNetworkPublic} },
		"unsupported option type": func(m *Manifest) { m.ImportJob.Options[0].Type = "secret" },
		"service with timeout": func(m *Manifest) {
			m.Lifecycle = LifecycleService
			m.Resources.TimeoutMinutes = 5
		},
		"id without prefix": func(m *Manifest) { m.ID = "ghost" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			manifest := validManifest()
			mutate(&manifest)
			if _, err := Normalize(manifest); !errors.Is(err, ErrInvalid) {
				t.Fatalf("Normalize() error = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestServicePluginNeedsNoImportJob(t *testing.T) {
	t.Parallel()
	manifest := validManifest()
	manifest.Lifecycle = LifecycleService
	manifest.ImportJob = nil
	manifest.Permissions = []string{PermissionNetworkPublic}
	if _, err := Normalize(manifest); err != nil {
		t.Fatalf("service manifest rejected: %v", err)
	}
}

func TestPermissionHelpers(t *testing.T) {
	t.Parallel()
	if !IsSubset([]string{PermissionContentImport}, []string{PermissionContentImport, PermissionMediaImport}) {
		t.Fatal("subset not detected")
	}
	if IsSubset([]string{PermissionNetworkPublic}, []string{PermissionContentImport}) {
		t.Fatal("new permission treated as subset")
	}
	scopes := TokenScopes([]string{PermissionContentImport})
	if !slices.Equal(scopes, []string{ScopeRuntime, PermissionContentImport}) {
		t.Fatalf("token scopes = %v", scopes)
	}
	described := DescribePermissions([]string{"legacy:thing"})
	if len(described) != 1 || described[0].Risk != RiskHigh {
		t.Fatalf("unknown permission must be shown as high risk: %+v", described)
	}
	if _, err := NormalizePermissions([]string{PermissionMediaImport, PermissionMediaImport}); err != nil {
		t.Fatalf("duplicates must be collapsed, got %v", err)
	}
}

// The migrators shipped with the CMS must install on every release.
func TestShippedSidecarManifestsAreValid(t *testing.T) {
	paths, err := filepath.Glob(filepath.Join("..", "..", "sidecars", "*", FileName))
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no shipped sidecar manifests found")
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			manifest, err := Parse(file)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := manifest.Entrypoint("linux-amd64"); !ok {
				t.Error("shipped plugins must run on linux-amd64")
			}
		})
	}
}

func TestParseRejectsUnknownFields(t *testing.T) {
	if _, err := Parse(strings.NewReader(`{"id":"sidecar.x","scopes":["import:write"]}`)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("Parse error = %v, want ErrInvalid", err)
	}
}
