package plugins

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/pluginmanifest"
	"github.com/walnut-cms/walnutcms/internal/pluginpkg"
)

// packageFileSuffix names stored packages <checksum>.cms-plugin.zip so a
// version is immutable once written and concurrent installs never overwrite
// a file a runner may be downloading.
const packageFileSuffix = ".cms-plugin.zip"

var packageChecksumPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

type InstallSidecarPackageInput struct {
	PackagePath string
	SiteID      string
}

// InstallSidecarPackage validates a package, stores it, and records the
// plugin. A new plugin waits for permission approval. An update keeps its
// approval only when it asks for no permission beyond those already
// granted; otherwise it waits for approval again and stops running.
func (m *Manager) InstallSidecarPackage(ctx context.Context, input InstallSidecarPackageInput) (*Detail, error) {
	input.SiteID = strings.TrimSpace(input.SiteID)
	if input.PackagePath == "" || input.SiteID == "" {
		return nil, fmt.Errorf("%w: package and site_id are required", ErrInvalidPackage)
	}

	var site models.Site
	if err := database.DB.First(&site, "id = ?", input.SiteID).Error; err != nil {
		return nil, err
	}

	inspection, err := pluginpkg.Inspect(input.PackagePath)
	if err != nil {
		if errors.Is(err, pluginpkg.ErrInvalid) {
			return nil, fmt.Errorf("%w: %v", ErrInvalidPackage, err)
		}
		return nil, err
	}

	err = m.withPackageInstallLock(ctx, func() error {
		return m.commitSidecarPackage(input, site, inspection)
	})
	if err != nil {
		return nil, err
	}
	return m.Detail(inspection.Manifest.ID)
}

func (m *Manager) withPackageInstallLock(ctx context.Context, work func() error) error {
	if m.cfg == nil || strings.TrimSpace(m.cfg.DatabaseURL) == "" {
		return fmt.Errorf("plugin installation database configuration is unavailable")
	}
	lockDB, err := database.OpenWithPool(
		ctx,
		m.cfg.DatabaseURL,
		1,
		1,
		m.cfg.DBConnMaxLifetime,
		m.cfg.DBConnMaxIdleTime,
	)
	if err != nil {
		return fmt.Errorf("open plugin installation coordination connection: %w", err)
	}
	lockSQLDB, err := lockDB.DB()
	if err != nil {
		return fmt.Errorf("open plugin installation coordination pool: %w", err)
	}
	defer lockSQLDB.Close()
	return coordination.WithAdvisoryLock(lockDB.WithContext(ctx), coordination.PluginPackageInstallLock, work)
}

// commitSidecarPackage runs while the cluster-wide package installation lock
// is held, so a shared plugin volume and the database agree on which package
// is current even when several API replicas receive installs.
func (m *Manager) commitSidecarPackage(input InstallSidecarPackageInput, site models.Site, inspection pluginpkg.Inspection) error {
	manifest := inspection.Manifest
	var existing models.Plugin
	err := database.DB.First(&existing, "id = ?", manifest.ID).Error
	creating := errors.Is(err, gorm.ErrRecordNotFound)
	if err != nil && !creating {
		return err
	}
	if !creating {
		if existing.Kind != string(models.PluginKindSidecar) {
			return fmt.Errorf("%w: %s is a built-in plugin", ErrInvalidPackage, manifest.ID)
		}
		if pluginSiteID(existing) != site.ID {
			return fmt.Errorf("%w: %s is installed for another site; uninstall it first", ErrInvalidPackage, manifest.ID)
		}
		if compareVersions(manifest.Version, existing.Version) <= 0 {
			return fmt.Errorf("%w: installed=%s package=%s", ErrVersionNotNewer, existing.Version, manifest.Version)
		}
	}

	storedPath, err := m.storePackage(input.PackagePath, manifest.ID, inspection.Checksum)
	if err != nil {
		return err
	}

	manifestMap, err := manifestToMap(manifest)
	if err != nil {
		return err
	}
	now := time.Now()

	record := models.Plugin{
		ID:                   manifest.ID,
		Name:                 manifest.Name,
		Description:          manifest.Description,
		Kind:                 string(models.PluginKindSidecar),
		Source:               "package",
		Version:              manifest.Version,
		SiteID:               &site.ID,
		Managed:              true,
		Lifecycle:            string(manifest.Lifecycle),
		PackagePath:          storedPath,
		PackageChecksum:      inspection.Checksum,
		PackageSize:          inspection.Size,
		Manifest:             manifestMap,
		RequestedPermissions: models.JSONStringSlice(manifest.Permissions),
		GrantedPermissions:   models.JSONStringSlice{},
		ApprovalState:        models.PluginApprovalPending,
		Capabilities:         models.JSONStringSlice(manifest.Permissions),
		RuntimeState:         string(models.PluginRuntimeStateDisabled),
		HealthStatus:         string(models.PluginHealthInactive),
		StatusPayload:        models.JSONMap{},
		InstalledAt:          &now,
	}

	return database.DB.Transaction(func(tx *gorm.DB) error {
		if creating {
			return tx.Create(&record).Error
		}
		// Decide the carried-over approval from the row as it is now, under
		// its lock, so a concurrent revoke or approval is never overwritten
		// and a dispatch waiting on the lock sees the new package and grants.
		var current models.Plugin
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "id = ?", manifest.ID).Error; err != nil {
			return err
		}
		approvalState, granted := carriedApproval(current, manifest)
		updates := map[string]interface{}{
			"name":                  record.Name,
			"description":           record.Description,
			"version":               record.Version,
			"lifecycle":             record.Lifecycle,
			"package_path":          record.PackagePath,
			"package_checksum":      record.PackageChecksum,
			"package_size":          record.PackageSize,
			"manifest":              record.Manifest,
			"requested_permissions": record.RequestedPermissions,
			"granted_permissions":   granted,
			"approval_state":        approvalState,
			"capabilities":          record.Capabilities,
			"installed_at":          &now,
			"consecutive_failures":  0,
			"next_retry_at":         nil,
			"retry_version":         "",
			"last_error":            nil,
			"updated_at":            now,
		}
		if approvalState != models.PluginApprovalApproved {
			// A plugin waiting for approval is off. Turning it back on is
			// the admin's choice when approving, so an approval without
			// "enable" never starts the new version.
			updates["approved_at"] = nil
			updates["approved_by"] = nil
			updates["enabled"] = false
			updates["disabled_at"] = now
			updates["runtime_state"] = string(models.PluginRuntimeStateDisabled)
			updates["health_status"] = string(models.PluginHealthInactive)
		}
		if err := tx.Model(&models.Plugin{}).Where("id = ?", manifest.ID).Updates(updates).Error; err != nil {
			return err
		}
		// Runs of the previous version keep their own package checksum; the
		// next runner sync stops them because it no longer matches.
		return requestStopActiveRuns(tx, manifest.ID, "plugin package was updated")
	})
}

// carriedApproval decides what an update keeps: an approved plugin whose new
// version asks for nothing new stays approved, with the grant narrowed to
// what the version requests. Anything else goes back to pending with no
// grant, so the admin reviews the new request.
func carriedApproval(current models.Plugin, manifest pluginmanifest.Manifest) (string, models.JSONStringSlice) {
	if current.ApprovalState == models.PluginApprovalApproved && pluginmanifest.IsSubset(manifest.Permissions, current.GrantedPermissions) {
		return models.PluginApprovalApproved, models.JSONStringSlice(manifest.Permissions)
	}
	return models.PluginApprovalPending, models.JSONStringSlice{}
}

func (m *Manager) storePackage(source, pluginID, checksum string) (string, error) {
	baseDir, err := m.pluginBaseDir()
	if err != nil {
		return "", err
	}
	pluginDir := filepath.Join(baseDir, pluginID)
	target := filepath.Join(pluginDir, checksum+packageFileSuffix)
	if err := pluginpkg.EnsureWithin(baseDir, target); err != nil {
		return "", err
	}
	if info, err := os.Stat(target); err == nil && info.Mode().IsRegular() {
		if existing, hashErr := pluginpkg.FileSHA256(target); hashErr == nil && existing == checksum {
			return target, nil
		}
	}
	if err := os.MkdirAll(pluginDir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(pluginDir, ".upload-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	src, err := os.Open(source)
	if err != nil {
		_ = tmp.Close()
		return "", err
	}
	_, copyErr := io.Copy(tmp, src)
	_ = src.Close()
	syncErr := tmp.Sync()
	closeErr := tmp.Close()
	if err := errors.Join(copyErr, syncErr, closeErr); err != nil {
		return "", err
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return "", err
	}
	return target, nil
}

// PruneSupersededPackages removes stored packages that are neither current
// nor used by an active run. It is janitorial work for the elected worker.
func (m *Manager) PruneSupersededPackages(ctx context.Context) error {
	baseDir, err := m.pluginBaseDir()
	if err != nil {
		return err
	}
	directories, err := os.ReadDir(baseDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var installed []string
	if err := database.DB.Model(&models.Plugin{}).
		Where("kind = ? AND managed = ?", string(models.PluginKindSidecar), true).Pluck("id", &installed).Error; err != nil {
		return err
	}
	var errs []error
	for _, directory := range directories {
		// Dot directories hold runner state such as jobs and audit spools.
		if !directory.IsDir() || strings.HasPrefix(directory.Name(), ".") {
			continue
		}
		pluginID := directory.Name()
		entries, err := os.ReadDir(filepath.Join(baseDir, pluginID))
		// An uninstalled plugin keeps its packages when a backup was reading
		// them, so its directory is checked even with a single package left.
		if err != nil || len(entries) == 0 || (len(entries) == 1 && slices.Contains(installed, pluginID)) {
			continue
		}
		if err := m.withPackageInstallLock(ctx, func() error {
			return m.prunePluginPackages(ctx, baseDir, pluginID)
		}); err != nil {
			errs = append(errs, fmt.Errorf("prune %s: %w", pluginID, err))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) prunePluginPackages(ctx context.Context, baseDir, pluginID string) error {
	// An uninstalled plugin has no record and keeps no package.
	var current models.Plugin
	if err := database.DB.Select("id", "package_checksum").First(&current, "id = ?", pluginID).Error; err != nil &&
		!errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	keep := map[string]bool{current.PackageChecksum: true}
	var active []string
	if err := database.DB.Model(&models.PluginRun{}).
		Where("plugin_id = ? AND status IN ?", pluginID, models.PluginRunActiveStatuses).
		Pluck("package_checksum", &active).Error; err != nil {
		return err
	}
	for _, checksum := range active {
		keep[checksum] = true
	}
	pluginDir := filepath.Join(baseDir, pluginID)
	entries, err := os.ReadDir(pluginDir)
	if err != nil {
		return err
	}
	cutoff := time.Now().Add(-time.Hour)
	var superseded []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".upload-") {
			// Leftover from an interrupted upload; skip ones still in flight.
			if info, err := entry.Info(); err == nil && info.ModTime().Before(cutoff) {
				_ = os.Remove(filepath.Join(pluginDir, name))
			}
			continue
		}
		checksum := strings.TrimSuffix(name, packageFileSuffix)
		if !packageChecksumPattern.MatchString(checksum) || checksum == name || keep[checksum] {
			continue
		}
		superseded = append(superseded, filepath.Join(pluginDir, name))
	}
	if len(superseded) == 0 {
		return nil
	}
	err = coordination.WhileStoredFilesRemovable(ctx, database.DB, func() error {
		for _, path := range superseded {
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		if current.ID == "" {
			_ = os.Remove(pluginDir) // Fails, harmlessly, unless it is empty.
		}
		return nil
	})
	if errors.Is(err, coordination.ErrLockHeld) {
		return nil // A backup is reading packages; the next pass removes them.
	}
	return err
}

// removePluginPackages deletes every stored package of a plugin. While a
// backup is reading them they stay, and PruneSupersededPackages removes them.
func (m *Manager) removePluginPackages(ctx context.Context, pluginID string) error {
	baseDir, err := m.pluginBaseDir()
	if err != nil {
		return err
	}
	pluginDir := filepath.Join(baseDir, pluginID)
	if err := pluginpkg.EnsureWithin(baseDir, pluginDir); err != nil {
		return err
	}
	err = coordination.WhileStoredFilesRemovable(ctx, database.DB, func() error {
		return os.RemoveAll(pluginDir)
	})
	if errors.Is(err, coordination.ErrLockHeld) {
		return nil
	}
	return err
}

// PackageDirectory returns the directory that holds one subdirectory of
// packages per installed plugin.
func (m *Manager) PackageDirectory() (string, error) {
	return m.pluginBaseDir()
}

func (m *Manager) pluginBaseDir() (string, error) {
	dir := "plugins"
	if m.cfg != nil && strings.TrimSpace(m.cfg.PluginDir) != "" {
		dir = strings.TrimSpace(m.cfg.PluginDir)
	}
	return filepath.Abs(dir)
}

func compareVersions(a, b string) int {
	aParts := strings.Split(strings.TrimSpace(a), ".")
	bParts := strings.Split(strings.TrimSpace(b), ".")
	maxLen := len(aParts)
	if len(bParts) > maxLen {
		maxLen = len(bParts)
	}

	for i := 0; i < maxLen; i++ {
		aPart, bPart := "0", "0"
		if i < len(aParts) {
			aPart = aParts[i]
		}
		if i < len(bParts) {
			bPart = bParts[i]
		}
		aNum, aErr := strconv.Atoi(aPart)
		bNum, bErr := strconv.Atoi(bPart)
		if aErr == nil && bErr == nil {
			if aNum > bNum {
				return 1
			}
			if aNum < bNum {
				return -1
			}
			continue
		}
		if cmp := strings.Compare(aPart, bPart); cmp != 0 {
			if cmp > 0 {
				return 1
			}
			return -1
		}
	}
	return 0
}
