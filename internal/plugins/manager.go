package plugins

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/config"
	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/observability"
)

// Manager owns plugin state. Built-in plugins run inside API processes and
// are reconciled here. Sidecar plugins never run inside the CMS: the manager
// installs and approves them, and plugin runners execute them through the
// runner API (see dispatch.go).
type Manager struct {
	cfg            *config.Config
	builtins       map[string]Runtime
	local          map[string]localRuntimeState
	failures       map[string]startFailureState
	mu             sync.RWMutex
	opMu           sync.Mutex
	nextGeneration uint64
	// siteEmail caches a cachedSiteEmail by site ID.
	siteEmail sync.Map
}

type localRuntimeState struct {
	Running    bool
	Version    string
	Generation uint64
	StartedAt  time.Time
}

// startFailureState tracks start retries for one plugin so a crash-looping
// or misconfigured runtime is retried with exponential backoff instead of
// churning tokens, restart counts, and logs on every reconcile tick.
type startFailureState struct {
	version   string
	attempts  int
	nextRetry time.Time
}

const (
	startRetryBaseDelay = 5 * time.Second
	startRetryMaxDelay  = 5 * time.Minute
	// startRetryMaxShift caps the backoff exponent so the shift cannot
	// overflow; 5s<<6 already exceeds startRetryMaxDelay.
	startRetryMaxShift    = 6
	pluginStabilityWindow = time.Minute
)

var (
	instance     *Manager
	instanceOnce sync.Once
)

// guardPluginCall is the single synchronous boundary for code owned by a
// plugin runtime. It keeps a plugin panic inside the operation that invoked
// it and records the stack in server logs for diagnosis.
func guardPluginCall[T any](pluginID, operation string, call func() T) (value T, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			observability.Default.PluginPanics.Inc()
			slog.Error("Plugin panicked", "plugin_id", pluginID, "operation", operation, "panic", recovered, "stack", string(debug.Stack()))
			err = &RuntimeError{PluginID: pluginID, Err: fmt.Errorf("%s panic: %v", operation, recovered)}
		}
	}()
	return call(), nil
}

func guardPluginError(pluginID, operation string, call func() error) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			observability.Default.PluginPanics.Inc()
			slog.Error("Plugin panicked", "plugin_id", pluginID, "operation", operation, "panic", recovered, "stack", string(debug.Stack()))
			err = &RuntimeError{PluginID: pluginID, Err: fmt.Errorf("%s panic: %v", operation, recovered)}
		}
	}()
	if callErr := call(); callErr != nil {
		return &RuntimeError{PluginID: pluginID, Err: callErr}
	}
	return nil
}

func newBuiltins() map[string]Runtime {
	return map[string]Runtime{
		EmailPluginID:  NewEmailPlugin(),
		BackupPluginID: NewBackupObjectStoragePlugin(),
		OpenAIPluginID: NewOpenAIPlugin(),
	}
}

// BuiltinIDs lists the built-in plugins this release includes.
func BuiltinIDs() []string {
	return slices.Sorted(maps.Keys(newBuiltins()))
}

func Init(cfg *config.Config) (*Manager, error) {
	var err error

	instanceOnce.Do(func() {
		manager := &Manager{
			cfg:      cfg,
			local:    make(map[string]localRuntimeState),
			failures: make(map[string]startFailureState),
			builtins: newBuiltins(),
		}
		if syncErr := manager.syncRegistry(); syncErr != nil {
			err = syncErr
			return
		}

		instance = manager
	})

	if err != nil {
		return nil, err
	}

	if instance == nil {
		return nil, fmt.Errorf("plugin manager not initialized")
	}

	return instance, nil
}

func Get() *Manager {
	return instance
}

func ResetForTests() {
	instance = nil
	instanceOnce = sync.Once{}
}

func (m *Manager) StartEnabled(ctx context.Context) error {
	var records []models.Plugin
	if err := database.DB.Where("enabled = ? AND kind = ?", true, string(models.PluginKindBuiltin)).Find(&records).Error; err != nil {
		return err
	}

	for _, record := range records {
		_ = m.start(ctx, record.ID)
	}

	return nil
}

// RunReconciler continuously converges database desired state into the
// built-in runtimes owned by this API process. Set reconcileImmediately only
// when the caller has not already completed a synchronous, fail-closed first
// reconciliation.
func (m *Manager) RunReconciler(
	ctx context.Context,
	paused func() bool,
	enterWork func() func(),
	reconcileImmediately bool,
) {
	reconcile := func() {
		leaveWork := func() {}
		if enterWork != nil {
			leaveWork = enterWork()
		}
		defer leaveWork()
		if paused != nil && paused() {
			return
		}
		if err := m.Reconcile(ctx); err != nil && ctx.Err() == nil {
			slog.Error("Failed to reconcile plugin runtimes", "error", err)
		}
	}
	if reconcileImmediately {
		reconcile()
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reconcile()
		}
	}
}

// SyncRegistry reconciles built-in plugin descriptors after startup or a
// database restore. Runtime reconciliation is handled separately.
func (m *Manager) SyncRegistry() error {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	return m.syncRegistry()
}

// Reconcile converges database desired state into the runtimes owned by this
// process. A plugin that is misconfigured, crashes, or panics is an isolated
// incident: it is marked failed and skipped so the core CMS keeps running.
// Reconcile returns an error only when the reconciliation control plane
// itself fails (for example database reads or writes), so startup and the
// maintenance work gate can keep failing closed on infrastructure faults.
func (m *Manager) Reconcile(ctx context.Context) error {
	var records []models.Plugin
	if err := database.DB.Preload("Configs", "scope_type = ? AND scope_id = ?", string(models.PluginScopeGlobal), "").
		Where("kind = ?", string(models.PluginKindBuiltin)).Find(&records).Error; err != nil {
		return err
	}

	seen := make(map[string]struct{})
	var controlPlaneErrors []error
	for i := range records {
		record := records[i]
		if !m.supports(record) {
			continue
		}
		seen[record.ID] = struct{}{}
		local := m.localState(record.ID)
		if !record.Enabled {
			if err := m.resetFailureBackoff(record.ID); err != nil {
				controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("reset plugin %s retry state: %w", record.ID, err))
			}
			if local.Running {
				if err := m.stop(ctx, record.ID, models.PluginRuntimeStateDisabled, models.PluginHealthInactive); err != nil {
					controlPlaneErrors = appendIfControlPlane(controlPlaneErrors, "stop disabled plugin", record.ID, err)
					continue
				}
			}
			continue
		}
		version, err := m.runtimeVersion(record)
		if err != nil {
			// Inspecting desired state is control-plane work: without it the
			// plugin cannot be evaluated at all.
			controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("inspect plugin %s: %w", record.ID, err))
			continue
		}
		m.hydrateFailureBackoff(record.ID, version, record)
		if record.ConsecutiveFailures > 0 && record.RetryVersion != version {
			if err := database.DB.Model(&models.Plugin{}).Where("id = ?", record.ID).Updates(map[string]interface{}{
				"consecutive_failures": 0,
				"next_retry_at":        nil,
				"retry_version":        "",
			}).Error; err != nil {
				controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("clear stale plugin %s retry state: %w", record.ID, err))
				continue
			}
			record.ConsecutiveFailures = 0
			record.NextRetryAt = nil
			record.RetryVersion = ""
		}
		if local.Running && local.Version == version {
			if err := m.resetFailureBackoff(record.ID); err != nil {
				controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("reset plugin %s retry state: %w", record.ID, err))
			}
			continue
		}
		if local.Running {
			if err := m.stop(ctx, record.ID, models.PluginRuntimeStateStopped, models.PluginHealthInactive); err != nil {
				controlPlaneErrors = appendIfControlPlane(controlPlaneErrors, "reload plugin", record.ID, err)
				continue
			}
		}
		if configErr := m.recordConfigError(record); configErr != nil {
			// Retrying cannot help. Saving the settings starts the plugin.
			if err := m.isolateUnconfigured(record, configErr); err != nil {
				controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("persist unconfigured plugin %s: %w", record.ID, err))
			}
			continue
		}
		if !m.shouldRetryStart(record.ID, version) {
			continue
		}
		if err := m.start(ctx, record.ID); err != nil {
			if IsRuntimeFault(err) {
				// Isolated incident: start already marked the plugin failed.
				// Back off so a crash-looping plugin cannot churn tokens,
				// restart counts, or logs on every tick.
				if retryErr := m.scheduleStartRetry(record.ID, version); retryErr != nil {
					controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("persist plugin %s retry state: %w", record.ID, retryErr))
				}
				slog.Error("Plugin failed to start (isolated)", "plugin_id", record.ID, "error", err)
				continue
			}
			controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("start plugin %s: %w", record.ID, err))
			continue
		}
		if err := m.resetFailureBackoff(record.ID); err != nil {
			controlPlaneErrors = append(controlPlaneErrors, fmt.Errorf("reset plugin %s retry state: %w", record.ID, err))
		}
	}

	m.mu.RLock()
	running := make(map[string]localRuntimeState, len(m.local))
	for id, local := range m.local {
		running[id] = local
	}
	m.mu.RUnlock()
	for id, local := range running {
		if !local.Running {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		if err := m.stop(ctx, id, models.PluginRuntimeStateStopped, models.PluginHealthInactive); err != nil {
			controlPlaneErrors = appendIfControlPlane(controlPlaneErrors, "stop removed plugin", id, err)
		}
	}
	return errors.Join(controlPlaneErrors...)
}

// supports reports whether this release can run the plugin. A newer release
// may have registered built-ins that an older one does not include, and their
// rows stay behind after a rollback. The CMS ignores them; the newer release
// finds them unchanged after the next update.
func (m *Manager) supports(record models.Plugin) bool {
	if record.Kind != string(models.PluginKindBuiltin) {
		return true
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, ok := m.builtins[record.ID]
	return ok
}

// checkConfig returns a ConfigError when a built-in cannot run with config.
func (m *Manager) checkConfig(id string, config GlobalConfig) error {
	m.mu.RLock()
	runtime, ok := m.builtins[id]
	m.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	status, err := guardPluginCall(id, "config status", func() ConfigStatus {
		return runtime.ConfigStatus(config)
	})
	if err != nil {
		return err
	}
	if !status.IsConfigured {
		return &ConfigError{Missing: status.Missing}
	}
	return m.validateConfig(id, config)
}

func (m *Manager) validateConfig(id string, config GlobalConfig) error {
	m.mu.RLock()
	validator, ok := m.builtins[id].(configValidator)
	m.mu.RUnlock()
	if !ok {
		return nil
	}
	result, err := guardPluginCall(id, "validate config", func() error {
		return validator.ValidateConfig(config)
	})
	if err != nil {
		return err
	}
	return result
}

// recordConfigError returns the ConfigError that keeps an enabled built-in
// from starting. Other failures are left to the start attempt to report.
func (m *Manager) recordConfigError(record models.Plugin) *ConfigError {
	public, secrets, err := m.globalConfigFromRecord(record)
	if err != nil {
		return nil
	}
	var configErr *ConfigError
	errors.As(m.checkConfig(record.ID, GlobalConfig{Public: public, Secrets: secrets}), &configErr)
	return configErr
}

func (m *Manager) isolateUnconfigured(record models.Plugin, configErr *ConfigError) error {
	if err := m.clearFailureBackoff(record.ID); err != nil {
		return err
	}
	if record.RuntimeState == string(models.PluginRuntimeStateFailed) &&
		record.LastError != nil && *record.LastError == configErr.Error() {
		return nil
	}
	slog.Error("Enabled plugin is not configured (isolated)", "plugin_id", record.ID, "error", configErr)
	return m.markFailed(record.ID, configErr)
}

// appendIfControlPlane routes reconcile step errors: runtime faults are
// isolated (the manager already persisted plugin health) and only logged,
// while control-plane failures are collected so the caller can fail closed.
func appendIfControlPlane(errs []error, op, id string, err error) []error {
	if IsRuntimeFault(err) {
		slog.Error("Plugin operation failed (isolated)", "plugin_id", id, "operation", op, "error", err)
		return errs
	}
	return append(errs, fmt.Errorf("%s %s: %w", op, id, err))
}

// shouldRetryStart reports whether a previously failed start may be attempted
// again. Retries back off exponentially while the desired-state version is
// unchanged; any desired-state change (enable toggle, config save, package
// update) is encoded in the version and resets the backoff immediately.
func (m *Manager) shouldRetryStart(id, version string) bool {
	m.mu.RLock()
	failure, ok := m.failures[id]
	m.mu.RUnlock()
	if !ok || failure.version != version {
		return true
	}
	return !time.Now().Before(failure.nextRetry)
}

func (m *Manager) hydrateFailureBackoff(id, version string, record models.Plugin) {
	if record.ConsecutiveFailures <= 0 || record.NextRetryAt == nil || record.RetryVersion != version {
		return
	}
	m.mu.Lock()
	if _, exists := m.failures[id]; !exists {
		m.failures[id] = startFailureState{
			version:   version,
			attempts:  record.ConsecutiveFailures,
			nextRetry: *record.NextRetryAt,
		}
	}
	m.mu.Unlock()
}

func (m *Manager) scheduleStartRetry(id, version string) error {
	m.mu.Lock()
	failure := m.failures[id]
	if failure.version != version {
		failure = startFailureState{version: version}
	}
	shift := failure.attempts
	if shift > startRetryMaxShift {
		shift = startRetryMaxShift
	}
	delay := startRetryBaseDelay << shift
	// Add bounded jitter so multiple replicas or plugins cannot synchronize a
	// retry storm. Tests assert ranges rather than exact wall-clock values.
	jitter := 0.8 + rand.Float64()*0.4
	delay = time.Duration(float64(delay) * jitter)
	if delay > startRetryMaxDelay {
		delay = startRetryMaxDelay
	}
	failure.attempts++
	failure.nextRetry = time.Now().Add(delay)
	m.failures[id] = failure
	m.mu.Unlock()
	slog.Info("Plugin start retry scheduled", "plugin_id", id, "delay", delay)
	if database.DB == nil {
		return nil
	}
	return database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{
		"consecutive_failures": failure.attempts,
		"next_retry_at":        failure.nextRetry,
		"retry_version":        version,
	}).Error
}

func (m *Manager) resetFailureBackoff(id string) error {
	m.mu.Lock()
	_, existed := m.failures[id]
	delete(m.failures, id)
	m.mu.Unlock()
	if !existed {
		return nil
	}
	if database.DB == nil {
		return nil
	}
	return database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{
		"consecutive_failures": 0,
		"next_retry_at":        nil,
		"retry_version":        "",
	}).Error
}

// clearFailureBackoff persists an explicit desired-state reset even when this
// process has not hydrated the retry into memory (for example, after restart
// or when another replica recorded the failure).
func (m *Manager) clearFailureBackoff(id string) error {
	m.mu.Lock()
	delete(m.failures, id)
	m.mu.Unlock()
	if database.DB == nil {
		return nil
	}
	return database.DB.Model(&models.Plugin{}).
		Where("id = ? AND (consecutive_failures <> 0 OR next_retry_at IS NOT NULL OR retry_version <> '')", id).
		Updates(map[string]interface{}{
			"consecutive_failures": 0,
			"next_retry_at":        nil,
			"retry_version":        "",
		}).Error
}

func (m *Manager) Shutdown(ctx context.Context) error {
	var shutdownErrors []error
	func() {
		m.opMu.Lock()
		defer m.opMu.Unlock()

		m.mu.RLock()
		runtimes := make(map[string]Runtime, len(m.builtins))
		for id, runtime := range m.builtins {
			if m.local[id].Running {
				runtimes[id] = runtime
			}
		}
		m.mu.RUnlock()
		for id, runtime := range runtimes {
			if err := m.stopBuiltinRuntime(ctx, id, runtime); err != nil {
				shutdownErrors = append(shutdownErrors, err)
			}
		}
	}()
	return errors.Join(shutdownErrors...)
}

func (m *Manager) List() ([]Snapshot, error) {
	var records []models.Plugin
	if err := database.DB.Preload("Configs", "scope_type = ? AND scope_id = ?", string(models.PluginScopeGlobal), "").
		Order("kind, name").Find(&records).Error; err != nil {
		return nil, err
	}

	snapshots := make([]Snapshot, 0, len(records))
	for _, record := range records {
		if !m.supports(record) {
			continue
		}
		snapshot, err := m.snapshot(record)
		if err != nil {
			return nil, err
		}
		snapshots = append(snapshots, snapshot)
	}

	return snapshots, nil
}

func (m *Manager) Detail(id string) (*Detail, error) {
	record, err := m.loadPlugin(id)
	if err != nil {
		return nil, err
	}

	snapshot, err := m.snapshot(*record)
	if err != nil {
		return nil, err
	}

	detail := &Detail{Snapshot: snapshot}
	publicConfig, secrets, err := m.globalConfigFromRecord(*record)
	if err != nil {
		return nil, err
	}

	m.mu.RLock()
	runtime, ok := m.builtins[id]
	m.mu.RUnlock()
	if ok {
		globalConfig, runtimeErr := guardPluginCall(id, "detail", func() map[string]interface{} {
			return runtime.Detail(GlobalConfig{
				Public:  publicConfig,
				Secrets: secrets,
			})
		})
		if runtimeErr != nil {
			detail.RuntimeState = string(models.PluginRuntimeStateFailed)
			detail.HealthStatus = string(models.PluginHealthFailed)
			detail.LastError = runtimeErr.Error()
			if persistErr := m.quarantineBuiltinRuntimeChecked(id, runtimeErr); persistErr != nil {
				return nil, &ControlPlaneError{Err: fmt.Errorf("persist plugin detail failure: %w", persistErr)}
			}
		} else {
			detail.GlobalConfig = globalConfig
		}
	}
	if id == EmailPluginID {
		if detail.OwnEmailSites, err = ownEmailSites(); err != nil {
			return nil, err
		}
	}

	return detail, nil
}

func (m *Manager) SetEnabled(ctx context.Context, id string, enabled bool) (*Detail, error) {
	record, err := m.loadPlugin(id)
	if err != nil {
		return nil, err
	}
	if record.Kind == string(models.PluginKindSidecar) {
		if err := m.setSidecarEnabled(ctx, record.ID, enabled); err != nil {
			return nil, err
		}
		return m.Detail(id)
	}
	if enabled {
		public, secrets, err := m.globalConfigFromRecord(*record)
		if err != nil {
			return nil, err
		}
		if err := m.checkConfig(id, GlobalConfig{Public: public, Secrets: secrets}); err != nil {
			return nil, err
		}
	}

	now := time.Now()
	updates := map[string]interface{}{
		"enabled": enabled,
	}

	if enabled {
		updates["enabled_at"] = now
		updates["disabled_at"] = nil
	} else {
		updates["disabled_at"] = now
		updates["runtime_state"] = string(models.PluginRuntimeStateDisabled)
		updates["health_status"] = string(models.PluginHealthInactive)
		updates["last_error"] = nil
	}

	if err := database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return nil, err
	}

	// Builtins execute in every API process, so update this API immediately;
	// peer APIs converge through their reconcilers.
	//
	// The start/stop attempt is best-effort: the desired state is already
	// persisted, so a runtime failure must not fail this call. The plugin is
	// marked failed and the reconciler retries with backoff; callers receive
	// the converged Detail whose runtime_state/last_error describe the
	// observed state.
	if enabled {
		if err := m.clearFailureBackoff(id); err != nil {
			return nil, err
		}
	}
	if m.cfg == nil || m.cfg.ProcessRole != "worker" {
		if enabled {
			if err := m.start(ctx, id); err != nil {
				if !IsRuntimeFault(err) {
					return nil, err
				}
				updated, loadErr := m.loadPlugin(id)
				if loadErr == nil {
					if version, versionErr := m.runtimeVersion(*updated); versionErr == nil {
						if retryErr := m.scheduleStartRetry(id, version); retryErr != nil {
							return nil, retryErr
						}
					}
				}
			}
		} else {
			if err := m.stop(ctx, id, models.PluginRuntimeStateDisabled, models.PluginHealthInactive); err != nil && !IsRuntimeFault(err) {
				return nil, err
			}
		}
	}

	return m.Detail(id)
}

// UpdateGlobalConfig merges public and secrets into the stored settings; a
// blank secret keeps the stored one. Settings of an enabled built-in must stay
// complete, so it is never left on in a state it cannot run in.
func (m *Manager) UpdateGlobalConfig(ctx context.Context, id string, public map[string]interface{}, secrets map[string]string) (*Detail, error) {
	record, err := m.loadPlugin(id)
	if err != nil {
		return nil, err
	}

	check := func(GlobalConfig) error { return nil }
	if record.Kind == string(models.PluginKindBuiltin) {
		check = func(config GlobalConfig) error {
			if record.Enabled {
				return m.checkConfig(id, config)
			}
			return m.validateConfig(id, config)
		}
	}
	if err := m.mergeConfig(id, models.PluginScopeGlobal, "", public, secrets, check); err != nil {
		return nil, err
	}

	record, err = m.loadPlugin(id)
	if err != nil {
		return nil, err
	}

	if record.Enabled && record.Kind == string(models.PluginKindBuiltin) && (m.cfg == nil || m.cfg.ProcessRole != "worker") {
		if err := m.clearFailureBackoff(id); err != nil {
			return nil, err
		}
		if err := m.stop(ctx, id, models.PluginRuntimeStateStopped, models.PluginHealthInactive); err != nil {
			if !IsRuntimeFault(err) {
				return nil, err
			}
			return m.Detail(id)
		}
		if err := m.start(ctx, id); err != nil && !IsRuntimeFault(err) {
			return nil, err
		}
	}

	return m.Detail(id)
}

// mergeConfig merges public and secrets into the settings stored for one
// scope, and saves the result if check accepts it. A blank secret keeps the
// stored one.
func (m *Manager) mergeConfig(id string, scope models.PluginScopeType, scopeID string, public map[string]interface{}, secrets map[string]string, check func(GlobalConfig) error) error {
	configRecord, err := m.loadScopedConfig(id, scope, scopeID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		configRecord = &models.PluginConfig{PluginID: id, ScopeType: string(scope), ScopeID: scopeID}
	} else if err != nil {
		return err
	}
	if configRecord.ConfigJSON == nil {
		configRecord.ConfigJSON = models.JSONMap{}
	}
	for key, value := range public {
		configRecord.ConfigJSON[key] = value
	}

	merged, err := m.decryptConfigSecrets(configRecord.SecretJSONEncrypted)
	if err != nil {
		return err
	}
	for key, value := range secrets {
		if strings.TrimSpace(value) == "" {
			continue
		}
		merged[key] = value
	}
	if err := check(GlobalConfig{Public: configRecord.ConfigJSON, Secrets: merged}); err != nil {
		return err
	}

	configRecord.SecretJSONEncrypted, err = cmscrypto.EncryptMap(m.cfg.AppEncryptionKey, merged)
	if err != nil {
		return err
	}
	return database.DB.Clauses(clause.OnConflict{
		Columns: []clause.Column{
			{Name: "plugin_id"},
			{Name: "scope_type"},
			{Name: "scope_id"},
		},
		DoUpdates: clause.Assignments(map[string]interface{}{
			"config_json":           configRecord.ConfigJSON,
			"secret_json_encrypted": configRecord.SecretJSONEncrypted,
			"updated_at":            time.Now(),
		}),
	}).Create(configRecord).Error
}

func (m *Manager) IsEmailConfigured() bool {
	return m.localState(EmailPluginID).Running
}

// EmailHasRun reports whether the email plugin ever started, even if it has
// since been turned off or its settings no longer work.
func (m *Manager) EmailHasRun() (bool, error) {
	record, err := m.loadPlugin(EmailPluginID)
	if err != nil {
		return false, err
	}
	return record.LastStartedAt != nil, nil
}

func (m *Manager) IsAIConfigured() bool {
	return m.localState(OpenAIPluginID).Running
}

// quarantineBuiltinRuntime removes a fatally unavailable builtin from local
// availability immediately, persists its failed health, and applies the same
// retry policy used for start failures. This prevents reconciliation from
// treating a broken runtime as healthy merely because Start once succeeded.
func (m *Manager) quarantineBuiltinRuntime(id string, failure error) {
	if err := m.quarantineBuiltinRuntimeChecked(id, failure); err != nil {
		slog.Error("Failed to quarantine plugin after runtime failure", "plugin_id", id, "error", err)
	}
}

func (m *Manager) quarantineBuiltinRuntimeChecked(id string, failure error) error {
	observability.Default.PluginFailures.WithLabelValues("runtime").Inc()
	m.markLocalStopped(id)
	if database.DB == nil {
		return nil
	}
	if err := m.markFailed(id, failure); err != nil {
		return fmt.Errorf("persist failed health: %w", err)
	}
	record, err := m.loadPlugin(id)
	if err != nil {
		return fmt.Errorf("load plugin after failure: %w", err)
	}
	version, err := m.runtimeVersion(*record)
	if err != nil {
		return fmt.Errorf("inspect plugin after failure: %w", err)
	}
	if err := m.scheduleStartRetry(id, version); err != nil {
		return fmt.Errorf("schedule retry after failure: %w", err)
	}
	return nil
}

// runningBuiltin resolves a locally running builtin together with the
// generation of the runtime instance that will serve the call.
func (m *Manager) runningBuiltin(id string) (Runtime, uint64, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	local := m.local[id]
	runtime, ok := m.builtins[id]
	if !local.Running || !ok {
		return nil, 0, false
	}
	return runtime, local.Generation, true
}

// builtinCallError quarantines the serving runtime instance after a panic or
// a fatal unavailability report. Ordinary call errors are returned unchanged.
func (m *Manager) builtinCallError(id string, generation uint64, boundaryErr, callErr error) error {
	if boundaryErr != nil {
		m.quarantineBuiltinCall(id, generation, boundaryErr)
		return boundaryErr
	}
	if errors.Is(callErr, ErrNotConfigured) || errors.Is(callErr, ErrUnavailable) {
		m.quarantineBuiltinCall(id, generation, callErr)
	}
	return callErr
}

// quarantineBuiltinCall quarantines a builtin only while the instance that
// served the failed call is still the running one. A call that overlapped a
// deliberate stop, restart, or reconfiguration must not overwrite that
// lifecycle decision with a failure and a scheduled restart. Holding opMu
// orders this check against concurrent stop and start transitions.
func (m *Manager) quarantineBuiltinCall(id string, generation uint64, failure error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()
	local := m.localState(id)
	if !local.Running || local.Generation != generation {
		return
	}
	m.quarantineBuiltinRuntime(id, failure)
}

func (m *Manager) GenerateAI(ctx context.Context, request AIRequest) (map[string]interface{}, error) {
	runtime, generation, ok := m.runningBuiltin(OpenAIPluginID)
	if !ok {
		return nil, ErrUnavailable
	}
	aiRuntime, ok := runtime.(AIRuntime)
	if !ok {
		return nil, ErrUnavailable
	}

	type aiCallResult struct {
		result map[string]interface{}
		err    error
	}
	callResult, boundaryErr := guardPluginCall(OpenAIPluginID, "generate", func() aiCallResult {
		generated, generateErr := aiRuntime.Generate(ctx, request)
		return aiCallResult{result: generated, err: generateErr}
	})
	if err := m.builtinCallError(OpenAIPluginID, generation, boundaryErr, callResult.err); err != nil {
		return nil, err
	}
	return callResult.result, nil
}

func (m *Manager) SendEmail(ctx context.Context, message EmailMessage) error {
	runtime, generation, ok := m.runningBuiltin(EmailPluginID)
	if !ok {
		return ErrUnavailable
	}
	emailRuntime, ok := runtime.(EmailRuntime)
	if !ok {
		return ErrUnavailable
	}

	if message.SiteID != "" {
		own, err := m.siteEmailRuntime(ctx, message.SiteID)
		if err != nil {
			return err
		}
		if own != nil {
			// A failure here is about the site's own account, so it must not
			// mark the plugin failed and stop everyone else's email.
			callErr, boundaryErr := guardPluginCall(EmailPluginID, "send", func() error { return own.send(ctx, message) })
			return errors.Join(boundaryErr, callErr)
		}
	}

	callErr, boundaryErr := guardPluginCall(EmailPluginID, "send", func() error { return emailRuntime.Send(ctx, message) })
	return m.builtinCallError(EmailPluginID, generation, boundaryErr, callErr)
}

func (m *Manager) syncRegistry() error {
	if err := m.warnUnsupportedBuiltins(); err != nil {
		return err
	}
	for id, builtin := range m.builtins {
		descriptor, runtimeErr := guardPluginCall(id, "descriptor", builtin.Descriptor)
		if runtimeErr != nil {
			slog.Error("Plugin descriptor failed (isolated)", "plugin_id", id, "error", runtimeErr)
			if persistErr := m.markFailed(id, runtimeErr); persistErr != nil {
				// A missing row is expected if a newly introduced built-in cannot
				// describe itself. Other built-ins and core startup still proceed.
				slog.Error("Failed to persist plugin descriptor failure", "plugin_id", id, "error", persistErr)
			}
			continue
		}

		record := models.Plugin{
			ID:           descriptor.ID,
			Name:         descriptor.Name,
			Description:  descriptor.Description,
			Kind:         descriptor.Kind,
			Source:       descriptor.Source,
			Version:      descriptor.Version,
			Capabilities: descriptor.Capabilities,
		}

		var existingPlugins []models.Plugin
		err := database.DB.Where("id = ?", descriptor.ID).Limit(1).Find(&existingPlugins).Error
		if err != nil {
			return err
		}
		if len(existingPlugins) == 0 {
			record.RuntimeState = string(models.PluginRuntimeStateDisabled)
			record.HealthStatus = string(models.PluginHealthInactive)
			if createErr := database.DB.Create(&record).Error; createErr != nil {
				return createErr
			}
			continue
		}
		existing := existingPlugins[0]

		if updateErr := database.DB.Model(&existing).Updates(map[string]interface{}{
			"name":         descriptor.Name,
			"description":  descriptor.Description,
			"kind":         descriptor.Kind,
			"source":       descriptor.Source,
			"version":      descriptor.Version,
			"managed":      false,
			"site_id":      nil,
			"capabilities": models.JSONStringSlice(descriptor.Capabilities),
		}).Error; updateErr != nil {
			return updateErr
		}
	}

	return nil
}

func (m *Manager) warnUnsupportedBuiltins() error {
	var records []models.Plugin
	if err := database.DB.Select("id", "kind").Where("kind = ?", string(models.PluginKindBuiltin)).Find(&records).Error; err != nil {
		return err
	}
	for _, record := range records {
		if !m.supports(record) {
			slog.Warn("Ignoring a built-in plugin this release does not include", "plugin_id", record.ID)
		}
	}
	return nil
}

func (m *Manager) start(ctx context.Context, id string) (err error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	record, err := m.loadPlugin(id)
	if err != nil {
		return err
	}
	if m.localState(id).Running {
		return nil
	}

	runtime, ok := m.builtins[id]
	if !ok {
		return ErrNotFound
	}

	publicConfig, secrets, err := m.loadGlobalConfig(id)
	if err != nil {
		if IsRuntimeFault(err) {
			if persistErr := m.markFailed(id, err); persistErr != nil {
				return errors.Join(err, &ControlPlaneError{Err: fmt.Errorf("persist plugin config failure: %w", persistErr)})
			}
		}
		return err
	}

	if err := database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{
		"runtime_state": string(models.PluginRuntimeStateStarting),
		"health_status": string(models.PluginHealthInactive),
		"last_error":    nil,
	}).Error; err != nil {
		return err
	}

	if runtimeErr := guardPluginError(id, "start", func() error {
		return runtime.Start(ctx, GlobalConfig{
			Public:  publicConfig,
			Secrets: secrets,
		})
	}); runtimeErr != nil {
		if persistErr := m.markFailed(id, runtimeErr); persistErr != nil {
			return errors.Join(runtimeErr, &ControlPlaneError{Err: fmt.Errorf("persist plugin failure: %w", persistErr)})
		}
		return runtimeErr
	}
	if err := m.markLocalRunning(*record, m.allocateGeneration()); err != nil {
		_ = guardPluginError(id, "cleanup after failed start", func() error { return runtime.Stop(ctx) })
		return err
	}

	now := time.Now()
	err = database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{
		"runtime_state":   string(models.PluginRuntimeStateRunning),
		"health_status":   string(models.PluginHealthHealthy),
		"last_error":      nil,
		"last_started_at": now,
	}).Error
	if err != nil {
		_ = guardPluginError(id, "cleanup after state persistence failure", func() error { return runtime.Stop(ctx) })
		m.markLocalStopped(id)
	}
	return err
}

func (m *Manager) stop(ctx context.Context, id string, state models.PluginRuntimeState, health models.PluginHealthStatus) (err error) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	m.mu.RLock()
	runtime, ok := m.builtins[id]
	m.mu.RUnlock()
	if !ok {
		return ErrNotFound
	}
	if err := m.stopBuiltinRuntime(ctx, id, runtime); err != nil {
		if persistErr := m.markFailed(id, err); persistErr != nil {
			return errors.Join(err, &ControlPlaneError{Err: fmt.Errorf("persist plugin stop failure: %w", persistErr)})
		}
		return err
	}

	return database.DB.Model(&models.Plugin{}).Where("id = ?", id).Updates(map[string]interface{}{
		"runtime_state": string(state),
		"health_status": string(health),
		"last_error":    nil,
	}).Error
}

// stopBuiltinRuntime withdraws process-local availability before invoking
// plugin-owned cleanup. A failed or panicking Stop must not leave a disabled
// builtin callable through this API process.
func (m *Manager) stopBuiltinRuntime(ctx context.Context, id string, runtime Runtime) error {
	m.markLocalStopped(id)
	return guardPluginError(id, "stop", func() error { return runtime.Stop(ctx) })
}

func (m *Manager) runtimeVersion(record models.Plugin) (string, error) {
	if record.Configs != nil {
		configUpdatedAt := int64(0)
		for i := range record.Configs {
			if record.Configs[i].ScopeType == string(models.PluginScopeGlobal) && record.Configs[i].ScopeID == "" {
				configUpdatedAt = record.Configs[i].UpdatedAt.UnixNano()
				break
			}
		}
		return fmt.Sprintf("%t|%s|%d", record.Enabled, record.Version, configUpdatedAt), nil
	}
	var configRecord models.PluginConfig
	err := database.DB.Where("plugin_id = ? AND scope_type = ? AND scope_id = ''", record.ID, string(models.PluginScopeGlobal)).
		First(&configRecord).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	configUpdatedAt := int64(0)
	if err == nil {
		configUpdatedAt = configRecord.UpdatedAt.UnixNano()
	}
	return fmt.Sprintf("%t|%s|%d", record.Enabled, record.Version, configUpdatedAt), nil
}

// allocateGeneration identifies one runtime instance so late events from a
// previous instance (a sidecar exit, a failed builtin call) cannot fail its
// successor. Callers must hold opMu.
func (m *Manager) allocateGeneration() uint64 {
	m.nextGeneration++
	return m.nextGeneration
}

func (m *Manager) markLocalRunning(record models.Plugin, generation uint64) error {
	version, err := m.runtimeVersion(record)
	if err != nil {
		return err
	}
	m.mu.Lock()
	m.local[record.ID] = localRuntimeState{
		Running:    true,
		Version:    version,
		Generation: generation,
		StartedAt:  time.Now(),
	}
	m.mu.Unlock()
	return nil
}

func (m *Manager) localState(id string) localRuntimeState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.local[id]
}

func (m *Manager) markLocalStopped(id string) {
	m.mu.Lock()
	local := m.local[id]
	local.Running = false
	local.Version = ""
	local.Generation = 0
	local.StartedAt = time.Time{}
	m.local[id] = local
	m.mu.Unlock()
}

func (m *Manager) markFailed(id string, failure error) error {
	message := failure.Error()
	if len(message) > 2000 {
		message = message[:2000]
	}
	return database.DB.Model(&models.Plugin{}).
		Where("id = ? AND (runtime_state <> ? OR last_error IS DISTINCT FROM ?)", id, string(models.PluginRuntimeStateFailed), message).
		Updates(map[string]interface{}{
			"runtime_state": string(models.PluginRuntimeStateFailed),
			"health_status": string(models.PluginHealthFailed),
			"last_error":    message,
			"restart_count": gorm.Expr("restart_count + 1"),
		}).Error
}

func (m *Manager) snapshot(record models.Plugin) (Snapshot, error) {
	status, runtimeFailed, err := m.configStatus(record)
	if err != nil {
		return Snapshot{}, err
	}

	snapshot := Snapshot{
		ID:                  record.ID,
		Name:                record.Name,
		Description:         record.Description,
		Kind:                record.Kind,
		Source:              record.Source,
		Version:             record.Version,
		Managed:             record.Managed,
		Enabled:             record.Enabled,
		RuntimeState:        record.RuntimeState,
		HealthStatus:        record.HealthStatus,
		Capabilities:        record.Capabilities,
		ConfigStatus:        status,
		LastHeartbeatAt:     record.LastHeartbeatAt,
		InstalledAt:         record.InstalledAt,
		RestartCount:        record.RestartCount,
		ConsecutiveFailures: record.ConsecutiveFailures,
		NextRetryAt:         record.NextRetryAt,
		LastStartedAt:       record.LastStartedAt,
	}
	if runtimeFailed {
		snapshot.RuntimeState = string(models.PluginRuntimeStateFailed)
		snapshot.HealthStatus = string(models.PluginHealthFailed)
	}

	if record.LastError != nil {
		snapshot.LastError = *record.LastError
	}

	snapshot.ApprovalState = record.ApprovalState
	if record.Kind == string(models.PluginKindSidecar) {
		if err := m.fillSidecarSnapshot(&snapshot, record); err != nil {
			return Snapshot{}, err
		}
	}

	return snapshot, nil
}

func (m *Manager) configStatus(record models.Plugin) (ConfigStatus, bool, error) {
	// Sidecars run out of process and carry their own config; nothing to
	// configure on the CMS side beyond the token minted at registration.
	if record.Kind == string(models.PluginKindSidecar) {
		return ConfigStatus{IsConfigured: true}, false, nil
	}

	publicConfig, secrets, err := m.globalConfigFromRecord(record)
	if err != nil {
		return ConfigStatus{}, false, err
	}

	m.mu.RLock()
	runtime, ok := m.builtins[record.ID]
	m.mu.RUnlock()
	if !ok {
		return ConfigStatus{}, false, ErrNotFound
	}

	status, runtimeErr := guardPluginCall(record.ID, "config status", func() ConfigStatus {
		return runtime.ConfigStatus(GlobalConfig{
			Public:  publicConfig,
			Secrets: secrets,
		})
	})
	if runtimeErr != nil {
		if persistErr := m.quarantineBuiltinRuntimeChecked(record.ID, runtimeErr); persistErr != nil {
			return ConfigStatus{}, true, &ControlPlaneError{Err: fmt.Errorf("persist plugin config-status failure: %w", persistErr)}
		}
		return ConfigStatus{IsConfigured: false, Missing: []string{"plugin runtime unavailable"}}, true, nil
	}
	return status, false, nil
}

func (m *Manager) loadPlugin(id string) (*models.Plugin, error) {
	var record models.Plugin
	if err := database.DB.Preload("Configs", "scope_type = ? AND scope_id = ?", string(models.PluginScopeGlobal), "").
		Where("id = ?", id).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if !m.supports(record) {
		return nil, ErrNotFound
	}

	return &record, nil
}

func (m *Manager) loadPluginConfig(id string) (*models.PluginConfig, error) {
	return m.loadScopedConfig(id, models.PluginScopeGlobal, "")
}

func (m *Manager) loadScopedConfig(id string, scope models.PluginScopeType, scopeID string) (*models.PluginConfig, error) {
	var record models.PluginConfig
	if err := database.DB.Where(
		"plugin_id = ? AND scope_type = ? AND scope_id = ?", id, string(scope), scopeID,
	).First(&record).Error; err != nil {
		return nil, err
	}

	return &record, nil
}

func (m *Manager) loadGlobalConfig(id string) (map[string]interface{}, map[string]string, error) {
	record, err := m.loadPluginConfig(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return map[string]interface{}{}, map[string]string{}, nil
	}
	if err != nil {
		return nil, nil, err
	}

	secrets, err := m.decryptConfigSecrets(record.SecretJSONEncrypted)
	if err != nil {
		// Stored secrets that cannot be decrypted are a plugin configuration
		// fault (wrong key, corrupted ciphertext), not a control-plane
		// failure; the plugin must be isolated, not crash the CMS.
		return nil, nil, &RuntimeError{PluginID: id, Err: fmt.Errorf("decrypt stored config: %w", err)}
	}

	publicConfig := map[string]interface{}{}
	for key, value := range record.ConfigJSON {
		publicConfig[key] = value
	}

	return publicConfig, secrets, nil
}

func (m *Manager) globalConfigFromRecord(record models.Plugin) (map[string]interface{}, map[string]string, error) {
	for i := range record.Configs {
		configRecord := record.Configs[i]
		if configRecord.ScopeType != string(models.PluginScopeGlobal) || configRecord.ScopeID != "" {
			continue
		}
		secrets, err := m.decryptConfigSecrets(configRecord.SecretJSONEncrypted)
		if err != nil {
			return nil, nil, &RuntimeError{PluginID: record.ID, Err: fmt.Errorf("decrypt stored config: %w", err)}
		}
		publicConfig := make(map[string]interface{}, len(configRecord.ConfigJSON))
		for key, value := range configRecord.ConfigJSON {
			publicConfig[key] = value
		}
		return publicConfig, secrets, nil
	}
	return map[string]interface{}{}, map[string]string{}, nil
}

func (m *Manager) decryptConfigSecrets(ciphertext string) (map[string]string, error) {
	return cmscrypto.DecryptMap(m.cfg.AppEncryptionKey, ciphertext)
}

func pluginSiteID(record models.Plugin) string {
	if record.SiteID == nil {
		return ""
	}
	return strings.TrimSpace(*record.SiteID)
}

func (m *Manager) GetGlobalConfig(id string) (map[string]interface{}, map[string]string, error) {
	return m.loadGlobalConfig(id)
}
