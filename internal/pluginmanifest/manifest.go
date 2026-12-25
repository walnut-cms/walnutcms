// Package pluginmanifest defines the sidecar plugin manifest (plugin.json),
// its validation rules, and the permission registry. It has no database or
// runtime dependencies so the CMS, the plugin runner, and tooling share one
// definition.
package pluginmanifest

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/runnerproto"
)

// APIVersion is the plugin API contract a manifest targets.
const APIVersion = "plugin.v1"

// FileName is the manifest's path inside a plugin package.
const FileName = "plugin.json"

const MaxBytes int64 = 1 << 20

var ErrInvalid = errors.New("invalid plugin manifest")

// Lifecycle decides when the runner starts a plugin.
type Lifecycle string

const (
	// LifecycleJob plugins start for one job and exit when it is done.
	LifecycleJob Lifecycle = "job"
	// LifecycleService plugins stay running while they are enabled.
	LifecycleService Lifecycle = "service"
)

// Resource bounds. Memory is a per-run ceiling the runner enforces; the job
// timeout bounds one job run.
const (
	DefaultMemoryMB       = 128
	MinMemoryMB           = runnerproto.MinMemoryMB
	MaxMemoryMB           = 4096
	DefaultTimeoutMinutes = 60
	MaxTimeoutMinutes     = 24 * 60
)

var (
	idPattern       = regexp.MustCompile(`^sidecar\.[a-z0-9][a-z0-9._-]{0,62}$`)
	versionPattern  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,63}$`)
	platformPattern = regexp.MustCompile(`^(linux|darwin|windows)-(amd64|arm64)$`)
	envKeyPattern   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	fieldPattern    = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// ValidPlatform reports whether platform is a supported "os-arch" pair, the
// form of manifest entrypoint keys and of the platform a runner reports.
func ValidPlatform(platform string) bool {
	return platformPattern.MatchString(platform)
}

// reservedEnv lists variables the runner owns. A manifest cannot set them, so
// a package can never redirect the runtime token, proxy, or loader.
var reservedEnv = map[string]bool{
	"PATH": true, "HOME": true, "TMPDIR": true, "TMP": true, "TEMP": true,
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true, "ALL_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true, "all_proxy": true,
	"GOMEMLIMIT": true, "GOMAXPROCS": true, "GODEBUG": true,
	"LD_PRELOAD": true, "LD_LIBRARY_PATH": true, "LD_AUDIT": true,
}

type Manifest struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Publisher   string            `json:"publisher,omitempty"`
	Version     string            `json:"version"`
	Kind        string            `json:"kind,omitempty"`
	APIVersion  string            `json:"api_version"`
	Lifecycle   Lifecycle         `json:"lifecycle"`
	Permissions []string          `json:"permissions"`
	Resources   Resources         `json:"resources"`
	Entrypoints map[string]string `json:"entrypoints"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	ImportJob   *ImportJobSpec    `json:"import_job,omitempty"`
}

// Resources are the limits a plugin asks for. Zero values take defaults.
type Resources struct {
	MemoryMB       int `json:"memory_mb,omitempty"`
	TimeoutMinutes int `json:"timeout_minutes,omitempty"`
}

// ImportJobSpec describes the import form the admin UI renders for a plugin.
type ImportJobSpec struct {
	Kind        string             `json:"kind"`
	Title       string             `json:"title"`
	Description string             `json:"description"`
	File        ImportFileSpec     `json:"file"`
	Options     []ImportOptionSpec `json:"options,omitempty"`
}

type ImportFileSpec struct {
	Field  string   `json:"field"`
	Label  string   `json:"label"`
	Accept []string `json:"accept,omitempty"`
}

type ImportOptionSpec struct {
	Key         string      `json:"key"`
	Type        string      `json:"type"`
	Label       string      `json:"label"`
	Description string      `json:"description,omitempty"`
	Placeholder string      `json:"placeholder,omitempty"`
	Required    bool        `json:"required,omitempty"`
	Default     interface{} `json:"default,omitempty"`
}

func CurrentPlatform() string {
	return runtime.GOOS + "-" + runtime.GOARCH
}

// Normalize validates m and returns a copy with trimmed fields, defaults
// applied, and permissions in registry order. Every caller that stores or
// executes a manifest goes through Normalize, so stored manifests are always
// valid.
func Normalize(m Manifest) (Manifest, error) {
	m.ID = strings.TrimSpace(m.ID)
	m.Name = strings.TrimSpace(m.Name)
	m.Description = strings.TrimSpace(m.Description)
	m.Publisher = strings.TrimSpace(m.Publisher)
	m.Version = strings.TrimSpace(m.Version)
	m.Kind = strings.TrimSpace(m.Kind)

	if !idPattern.MatchString(m.ID) {
		return Manifest{}, invalid("id must start with \"sidecar.\" and use only lowercase letters, numbers, dots, underscores, or hyphens")
	}
	if m.Name == "" || len(m.Name) > 100 {
		return Manifest{}, invalid("name is required and must be at most 100 characters")
	}
	if len(m.Description) > 500 || len(m.Publisher) > 100 {
		return Manifest{}, invalid("description or publisher is too long")
	}
	if !versionPattern.MatchString(m.Version) {
		return Manifest{}, invalid("version is required and may use letters, numbers, dots, plus, or hyphens")
	}
	if m.Kind != "" && m.Kind != "sidecar" {
		return Manifest{}, invalid("kind must be sidecar")
	}
	m.Kind = "sidecar"
	if m.APIVersion != APIVersion {
		return Manifest{}, invalid("api_version must be " + APIVersion)
	}

	switch m.Lifecycle {
	case LifecycleJob, LifecycleService:
	default:
		return Manifest{}, invalid("lifecycle must be job or service")
	}

	permissions, err := NormalizePermissions(m.Permissions)
	if err != nil {
		return Manifest{}, invalid(err.Error())
	}
	m.Permissions = permissions

	if m.Resources.MemoryMB == 0 {
		m.Resources.MemoryMB = DefaultMemoryMB
	}
	if m.Resources.MemoryMB < MinMemoryMB || m.Resources.MemoryMB > MaxMemoryMB {
		return Manifest{}, invalid(fmt.Sprintf("resources.memory_mb must be between %d and %d", MinMemoryMB, MaxMemoryMB))
	}
	if m.Lifecycle == LifecycleJob {
		if m.Resources.TimeoutMinutes == 0 {
			m.Resources.TimeoutMinutes = DefaultTimeoutMinutes
		}
		if m.Resources.TimeoutMinutes < 1 || m.Resources.TimeoutMinutes > MaxTimeoutMinutes {
			return Manifest{}, invalid(fmt.Sprintf("resources.timeout_minutes must be between 1 and %d", MaxTimeoutMinutes))
		}
	} else if m.Resources.TimeoutMinutes != 0 {
		return Manifest{}, invalid("resources.timeout_minutes only applies to job plugins")
	}

	if len(m.Entrypoints) == 0 {
		return Manifest{}, invalid("at least one entrypoint is required")
	}
	entrypoints := make(map[string]string, len(m.Entrypoints))
	for platform, entry := range m.Entrypoints {
		if !ValidPlatform(platform) {
			return Manifest{}, invalid(fmt.Sprintf("unsupported entrypoint platform %q", platform))
		}
		clean, err := CleanPackagePath(entry)
		if err != nil {
			return Manifest{}, invalid(fmt.Sprintf("entrypoint for %s: %v", platform, err))
		}
		entrypoints[platform] = clean
	}
	m.Entrypoints = entrypoints

	if len(m.Args) > 32 {
		return Manifest{}, invalid("at most 32 args are allowed")
	}
	for _, arg := range m.Args {
		if len(arg) > 512 || strings.ContainsRune(arg, 0) {
			return Manifest{}, invalid("args must be at most 512 characters without NUL bytes")
		}
	}
	if len(m.Env) > 32 {
		return Manifest{}, invalid("at most 32 env variables are allowed")
	}
	for key, value := range m.Env {
		if !envKeyPattern.MatchString(key) || reservedEnv[key] || strings.HasPrefix(key, "CMS_") {
			return Manifest{}, invalid(fmt.Sprintf("env %q is reserved or not an uppercase identifier", key))
		}
		if len(value) > 1024 || strings.ContainsRune(value, 0) {
			return Manifest{}, invalid(fmt.Sprintf("env %q value is too long or contains NUL", key))
		}
	}

	if err := validateImportJob(m); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

func (m Manifest) Entrypoint(platform string) (string, bool) {
	entry, ok := m.Entrypoints[platform]
	return entry, ok && entry != ""
}

func (m Manifest) Platforms() []string {
	platforms := make([]string, 0, len(m.Entrypoints))
	for platform := range m.Entrypoints {
		platforms = append(platforms, platform)
	}
	return platforms
}

func validateImportJob(m Manifest) error {
	spec := m.ImportJob
	if spec == nil {
		if m.Lifecycle == LifecycleJob {
			return invalid("job plugins must declare import_job so admins can start a job")
		}
		return nil
	}
	if !slices.Contains(m.Permissions, PermissionContentImport) && !slices.Contains(m.Permissions, PermissionMediaImport) {
		return invalid("import_job requires the content:import or media:import permission")
	}
	if !fieldPattern.MatchString(spec.Kind) || !fieldPattern.MatchString(spec.File.Field) {
		return invalid("import job kind and file field must be lowercase identifiers")
	}
	if strings.TrimSpace(spec.Title) == "" || len(spec.Title) > 100 || len(spec.Description) > 500 ||
		strings.TrimSpace(spec.File.Label) == "" || len(spec.File.Label) > 100 {
		return invalid("import job title, description, or file label is missing or too long")
	}
	if len(spec.Options) > 16 || len(spec.File.Accept) > 16 {
		return invalid("too many import options or accepted extensions")
	}
	seen := map[string]bool{"type_key": true}
	for _, option := range spec.Options {
		if !fieldPattern.MatchString(option.Key) || seen[option.Key] || option.Key == spec.File.Field {
			return invalid(fmt.Sprintf("invalid or duplicate import option %q", option.Key))
		}
		seen[option.Key] = true
		switch option.Type {
		case "text", "url", "boolean":
		default:
			return invalid(fmt.Sprintf("unsupported import option type %q", option.Type))
		}
		if strings.TrimSpace(option.Label) == "" || len(option.Label) > 100 || len(option.Description) > 300 || len(option.Placeholder) > 200 {
			return invalid("invalid import option label, description, or placeholder")
		}
	}
	return nil
}

// CleanPackagePath validates a package-relative path and returns it in
// slash form. Absolute paths and parent traversal are rejected.
func CleanPackagePath(value string) (string, error) {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if value == "" {
		return "", errors.New("path is required")
	}
	clean := path.Clean(value)
	if clean == "." || strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") || strings.Contains(clean, ":") {
		return "", errors.New("path must be relative and stay inside the package")
	}
	return clean, nil
}

// Parse reads a plugin.json strictly: unknown fields are rejected so a typo
// cannot silently drop a setting, and the result is normalized.
func Parse(r io.Reader) (Manifest, error) {
	decoder := json.NewDecoder(io.LimitReader(r, MaxBytes))
	decoder.DisallowUnknownFields()
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, invalid(fmt.Sprintf("invalid %s: %v", FileName, err))
	}
	return Normalize(manifest)
}

func invalid(message string) error {
	return fmt.Errorf("%w: %s", ErrInvalid, message)
}
