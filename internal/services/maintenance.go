package services

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const instanceStateID = "global"
const restoreRecoveryStateID = "global"
const maintenanceAdvisoryLock int64 = 0x57414c4e4d41494e        // "WALNMAIN"
const maintenanceTrafficAdvisoryLock int64 = 0x57414c4e54524146 // "WALNTRAF"
const apiTrafficGateConnectionCount = 2

const (
	maintenanceLeaseDuration      = 30 * time.Second
	maintenanceLeaseRefresh       = 10 * time.Second
	maintenanceLeaseFailureWindow = maintenanceLeaseDuration - maintenanceLeaseRefresh
	trafficGateHeartbeatInterval  = time.Second
	trafficGateHeartbeatTimeout   = 2 * time.Second
	// A lost coordination session is re-established in place. The process
	// stays drained until the shared locks are held again and process-local
	// state has been revalidated against the database.
	trafficGateRecoveryMinBackoff  = time.Second
	trafficGateRecoveryMaxBackoff  = 30 * time.Second
	trafficGateRecoveryLockTimeout = 30 * time.Second
	// The watcher wakes on maintenanceChannel; this interval only covers
	// notifications missed while the listener reconnects and leases that
	// expire without a final write.
	maintenanceWatcherSafetyInterval = 5 * time.Second
)

// maintenanceChannel wakes every process's maintenance watcher after durable
// maintenance state changes.
const maintenanceChannel = "walnut_maintenance"

var maintenanceWake = database.Subscribe(maintenanceChannel)

// NotifyMaintenanceChanged wakes every process's maintenance watcher. Inside a
// transaction the notification is delivered only when it commits.
func NotifyMaintenanceChanged(db *gorm.DB) error {
	return database.Notify(db, maintenanceChannel)
}

var ErrMaintenanceRecoveryRequired = errors.New("maintenance recovery is required before new operations can begin")

var (
	maintenanceMode         atomic.Bool
	instancePaused          atomic.Bool
	maintenanceStateVersion atomic.Int64
	apiTrafficGateUnhealthy atomic.Bool
	apiTrafficGateMu        sync.RWMutex
	apiTrafficGate          *apiTrafficDrainGate
)

type apiTrafficDrainGate struct {
	requests     sync.RWMutex
	stateMu      sync.Mutex
	pool         *sql.DB
	connections  []*sql.Conn
	beforeResume func(context.Context) error
	sharedHeld   bool
	drainPending bool
	draining     bool
	failed       bool
	cancel       context.CancelFunc
	done         chan struct{}
	lost         chan error
}

type durableMaintenanceState struct {
	active    bool
	updatedAt time.Time
}

func SetMaintenanceMode(enabled bool) {
	maintenanceMode.Store(enabled)
}

func IsMaintenanceMode() bool {
	return maintenanceMode.Load() || apiTrafficGateUnhealthy.Load()
}

// IsInstancePaused reports whether this is a copy restored onto a new server
// that nobody has activated yet. The server it was copied from may still be
// running, so a paused instance answers requests but does nothing on its own.
func IsInstancePaused() bool {
	return instancePaused.Load()
}

// IsBackgroundWorkPaused reports whether work that nobody is waiting for, such
// as sending, publishing, and cleaning up, has to wait.
func IsBackgroundWorkPaused() bool {
	return IsMaintenanceMode() || IsInstancePaused()
}

// InitializeMaintenanceWorkGate registers this process in the distributed
// restore drain barrier. db must be backed by a dedicated pool with room for
// apiTrafficGateConnectionCount pinned connections. Holding the shared lock on
// two independent sessions keeps the barrier intact while one failed session is
// detected and admitted API/background work drains.
// beforeResume reconciles process-local state while work is still blocked; an
// error keeps the process fail-closed and is retried by the maintenance watcher.
// When a session is lost the gate fails closed, drains admitted work, and then
// re-establishes its sessions in place with backoff; the process keeps running
// and resumes work only after revalidating its state. The returned channel
// reports each lost session for logging, and the closer releases the session
// locks and connections.
func InitializeMaintenanceWorkGate(
	ctx context.Context,
	db *gorm.DB,
	beforeResume func(context.Context) error,
) (func() error, <-chan error, error) {
	if db == nil {
		return nil, nil, fmt.Errorf("API traffic coordination database is unavailable")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	connections, err := acquireSharedTrafficConnections(ctx, sqlDB)
	if err != nil {
		return nil, nil, err
	}

	monitorCtx, cancel := context.WithCancel(ctx)
	gate := &apiTrafficDrainGate{
		pool:         sqlDB,
		connections:  connections,
		beforeResume: beforeResume,
		sharedHeld:   true,
		cancel:       cancel,
		done:         make(chan struct{}),
		lost:         make(chan error, 1),
	}
	apiTrafficGateMu.Lock()
	if apiTrafficGate != nil {
		apiTrafficGateMu.Unlock()
		cancel()
		_ = closeAPITrafficConnections(connections, true)
		return nil, nil, fmt.Errorf("API traffic gate is already initialized")
	}
	apiTrafficGateUnhealthy.Store(false)
	apiTrafficGate = gate
	apiTrafficGateMu.Unlock()
	go gate.monitor(monitorCtx)

	return func() error {
		gate.cancel()
		<-gate.done

		apiTrafficGateMu.Lock()
		if apiTrafficGate == gate {
			apiTrafficGate = nil
			apiTrafficGateUnhealthy.Store(false)
		}
		apiTrafficGateMu.Unlock()

		gate.stateMu.Lock()
		defer gate.stateMu.Unlock()
		var closeErrors []error
		closeErrors = append(closeErrors, closeAPITrafficConnections(gate.connections, gate.sharedHeld))
		gate.sharedHeld = false
		if gate.draining {
			gate.draining = false
			gate.requests.Unlock()
		}
		gate.connections = nil
		return errors.Join(closeErrors...)
	}, gate.lost, nil
}

func (g *apiTrafficDrainGate) monitor(ctx context.Context) {
	defer close(g.done)
	ticker := time.NewTicker(trafficGateHeartbeatInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := g.verifySharedLock(ctx); err != nil {
				if ctx.Err() != nil {
					return
				}
				// A drain or resume may already have failed the gate closed.
				if !errors.Is(err, errTrafficGateFailed) {
					g.reportFailure(err)
				}
				if !g.recover(ctx) {
					return
				}
				ticker.Reset(trafficGateHeartbeatInterval)
			}
		}
	}
}

func (g *apiTrafficDrainGate) reportFailure(err error) {
	g.failClosed()
	slog.Error("Maintenance work coordination lost; process drained until it is re-established", "error", err)
	select {
	case g.lost <- err:
	default:
	}
}

// recover re-establishes the coordination sessions after failClosed. It
// returns false only when ctx ends. Work stays blocked throughout: requests
// receive maintenance responses and background loops stay paused.
func (g *apiTrafficDrainGate) recover(ctx context.Context) bool {
	backoff := trafficGateRecoveryMinBackoff
	for {
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false
		case <-timer.C:
		}
		err := g.reestablish(ctx)
		if err == nil {
			slog.Info("Maintenance work coordination re-established; work resumed")
			return true
		}
		if ctx.Err() != nil {
			return false
		}
		slog.Warn("Maintenance work coordination still unavailable; process remains drained",
			"error", err, "retry_in", backoff)
		backoff = min(backoff*2, trafficGateRecoveryMaxBackoff)
	}
}

// reestablish acquires fresh shared locks and reopens work only after the
// same revalidation a resume performs. Holding the shared locks first means a
// restore cannot begin between the checks and reopening. The gate stays failed
// and stateMu stays held until revalidation finishes, so a maintenance watcher
// cannot drain the gate and release the new locks while recovery is still
// reloading state.
func (g *apiTrafficDrainGate) reestablish(ctx context.Context) error {
	lockCtx, cancel := context.WithTimeout(ctx, trafficGateRecoveryLockTimeout)
	connections, err := acquireSharedTrafficConnections(lockCtx, g.pool)
	cancel()
	if err != nil {
		return err
	}
	g.stateMu.Lock()
	defer g.stateMu.Unlock()

	if err := g.revalidateRecoveredSessions(ctx); err != nil {
		_ = closeAPITrafficConnections(connections, true)
		return err
	}
	g.connections = connections
	g.sharedHeld = true
	g.draining = false
	g.failed = false
	apiTrafficGateUnhealthy.Store(false)
	database.Wake(maintenanceChannel)
	return nil
}

// revalidateRecoveredSessions runs while reestablish holds the new shared
// locks and stateMu.
func (g *apiTrafficDrainGate) revalidateRecoveredSessions(ctx context.Context) error {
	db := database.GetDB()
	if db == nil {
		return fmt.Errorf("application database is unavailable")
	}
	state, err := readDurableMaintenanceState(db)
	if err != nil {
		return fmt.Errorf("revalidate durable maintenance state: %w", err)
	}
	if state.active {
		// The watcher drains this process for the maintenance in progress.
		maintenanceMode.Store(true)
	}
	// A restore may have completed while this process was disconnected, so
	// always reload process-local state before reopening work.
	if err := g.revalidateBeforeReopen(ctx, true); err != nil {
		return err
	}
	if !state.updatedAt.IsZero() {
		maintenanceStateVersion.Store(maintenanceVersion(state.updatedAt))
	}
	return nil
}

// revalidateBeforeReopen reloads process-local state that a restore may have
// invalidated. Callers hold the shared traffic locks, so no restore can begin
// until work reopens.
func (g *apiTrafficDrainGate) revalidateBeforeReopen(ctx context.Context, reloadSettings bool) error {
	if reloadSettings {
		if err := GetSettings().Reload(); err != nil {
			return fmt.Errorf("reload settings before leaving maintenance: %w", err)
		}
	}
	if err := database.CheckSchemaVersion(); err != nil {
		return fmt.Errorf("keep process drained for incompatible schema: %w", err)
	}
	if g.beforeResume != nil {
		if err := g.beforeResume(ctx); err != nil {
			return fmt.Errorf("reconcile process-local state before resuming work: %w", err)
		}
	}
	return nil
}

func acquireSharedTrafficConnections(ctx context.Context, pool *sql.DB) ([]*sql.Conn, error) {
	connections := make([]*sql.Conn, 0, apiTrafficGateConnectionCount)
	for range apiTrafficGateConnectionCount {
		connection, err := pool.Conn(ctx)
		if err != nil {
			_ = closeAPITrafficConnections(connections, true)
			return nil, err
		}
		if _, err := connection.ExecContext(ctx, "SELECT pg_advisory_lock_shared($1)", maintenanceTrafficAdvisoryLock); err != nil {
			// The session state is unknown after a failed lock call; discard
			// it so the pool cannot hand out a connection holding the lock.
			_ = connection.Raw(func(any) error { return driver.ErrBadConn })
			_ = connection.Close()
			_ = closeAPITrafficConnections(connections, true)
			return nil, err
		}
		connections = append(connections, connection)
	}
	return connections, nil
}

func (g *apiTrafficDrainGate) verifySharedLock(ctx context.Context) error {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	if g.failed {
		return errTrafficGateFailed
	}
	if len(g.connections) != apiTrafficGateConnectionCount {
		return fmt.Errorf("API traffic coordination connections are unavailable")
	}

	// A session-level advisory lock is held until this process unlocks it
	// (tracked by sharedHeld) or the session ends, so a live session proves
	// the lock. A ping avoids reading pg_locks, which takes every lock-manager
	// partition lock in PostgreSQL.
	for index, connection := range g.connections {
		heartbeatCtx, cancel := context.WithTimeout(ctx, trafficGateHeartbeatTimeout)
		var alive int
		err := connection.QueryRowContext(heartbeatCtx, "SELECT 1").Scan(&alive)
		cancel()
		if err != nil {
			return fmt.Errorf("check API traffic connection %d: %w", index+1, err)
		}
	}
	return nil
}

var errTrafficGateFailed = errors.New("API traffic gate has failed closed")

func (g *apiTrafficDrainGate) failClosed() {
	apiTrafficGateUnhealthy.Store(true)

	g.stateMu.Lock()
	if g.failed {
		g.stateMu.Unlock()
		return
	}
	g.failed = true
	wasShared := g.sharedHeld
	g.sharedHeld = false
	wasDraining := g.draining
	if wasDraining {
		g.draining = false
	}
	connections := g.connections
	g.connections = nil
	g.stateMu.Unlock()

	if wasDraining {
		g.requests.Unlock()
	} else {
		// Wait for work admitted before the failed heartbeat to finish. New API
		// requests observe apiTrafficGateUnhealthy and receive a maintenance
		// response, while background work remains paused.
		g.requests.Lock()
		//lint:ignore SA2001 Acquiring the write lock is the drain barrier; nothing runs inside it.
		g.requests.Unlock()
	}

	_ = closeAPITrafficConnections(connections, wasShared)
}

// EnterMaintenanceWork keeps background work in the local drain set for its
// full lifetime. It deliberately blocks during a restore; HTTP handlers must
// use TryEnterAPIRequest so clients receive an immediate maintenance response.
func EnterMaintenanceWork() func() {
	apiTrafficGateMu.RLock()
	gate := apiTrafficGate
	apiTrafficGateMu.RUnlock()
	if gate == nil {
		return func() {}
	}
	gate.requests.RLock()
	return gate.requests.RUnlock
}

// TryEnterAPIRequest admits an HTTP request only when it can join the current
// drain set immediately. The maintenance recheck while holding the read lock
// makes admission atomic with a pending drain: the request either finishes as
// pre-maintenance work or is rejected without queueing to run after resume.
func TryEnterAPIRequest() (func(), bool) {
	apiTrafficGateMu.RLock()
	gate := apiTrafficGate
	if gate == nil {
		apiTrafficGateMu.RUnlock()
		if IsMaintenanceMode() {
			return nil, false
		}
		return func() {}, true
	}
	if !gate.requests.TryRLock() {
		apiTrafficGateMu.RUnlock()
		return nil, false
	}
	apiTrafficGateMu.RUnlock()

	if IsMaintenanceMode() {
		gate.requests.RUnlock()
		return nil, false
	}
	return gate.requests.RUnlock, true
}

// WorkIsDrained reports whether maintenance has stopped the work of this
// process: what it had admitted has finished, and nothing starts until
// maintenance ends.
func WorkIsDrained() bool {
	gate := currentAPITrafficGate()
	// The state is locked for as long as the gate is changing.
	if gate == nil || !gate.stateMu.TryLock() {
		return false
	}
	defer gate.stateMu.Unlock()
	return gate.draining
}

func currentAPITrafficGate() *apiTrafficDrainGate {
	apiTrafficGateMu.RLock()
	defer apiTrafficGateMu.RUnlock()
	return apiTrafficGate
}

func (g *apiTrafficDrainGate) drain(ctx context.Context) error {
	g.stateMu.Lock()
	if g.failed {
		g.stateMu.Unlock()
		return errTrafficGateFailed
	}
	if g.drainPending || g.draining {
		g.stateMu.Unlock()
		return nil
	}
	g.drainPending = true
	g.stateMu.Unlock()

	// Go's RWMutex blocks new readers once this writer is waiting. Requests
	// admitted before maintenance finish first; later requests remain blocked.
	g.requests.Lock()
	g.stateMu.Lock()
	g.drainPending = false
	if g.failed {
		g.stateMu.Unlock()
		g.requests.Unlock()
		return errTrafficGateFailed
	}
	unlocked, err := unlockSharedTrafficConnections(ctx, g.connections)
	g.sharedHeld = false
	g.draining = true
	if err != nil {
		g.stateMu.Unlock()
		g.reportFailure(fmt.Errorf("release API traffic shared locks while draining: %w", err))
		return err
	}
	if !unlocked {
		g.stateMu.Unlock()
		g.reportFailure(fmt.Errorf("API traffic shared lock was not held while draining"))
		return fmt.Errorf("API traffic shared lock was not held")
	}
	g.stateMu.Unlock()
	return nil
}

func (g *apiTrafficDrainGate) resume(
	ctx context.Context,
	db *gorm.DB,
	observedState durableMaintenanceState,
	previousActive bool,
	previousVersion int64,
) (durableMaintenanceState, bool, error) {
	g.stateMu.Lock()
	defer g.stateMu.Unlock()
	if g.failed {
		return durableMaintenanceState{}, false, errTrafficGateFailed
	}
	if g.drainPending {
		return durableMaintenanceState{}, false, fmt.Errorf("API traffic gate is still draining")
	}
	if !g.draining {
		maintenanceMode.Store(false)
		return observedState, true, nil
	}
	acquired := make([]*sql.Conn, 0, len(g.connections))
	for _, connection := range g.connections {
		if _, err := connection.ExecContext(ctx, "SELECT pg_advisory_lock_shared($1)", maintenanceTrafficAdvisoryLock); err != nil {
			unlocked, releaseErr := unlockSharedTrafficConnections(context.Background(), acquired)
			if releaseErr != nil || !unlocked {
				// The exact per-session lock state is now uncertain. Mark it held so
				// the heartbeat fails the process closed instead of leaking a lock.
				g.sharedHeld = len(acquired) > 0
				if !unlocked && releaseErr == nil {
					releaseErr = fmt.Errorf("not every partially acquired API traffic shared lock was held")
				}
			}
			return durableMaintenanceState{}, false, errors.Join(err, releaseErr)
		}
		acquired = append(acquired, connection)
	}
	g.sharedHeld = true
	releaseShared := func() error {
		unlocked, err := unlockSharedTrafficConnections(context.Background(), acquired)
		if err != nil {
			return err
		}
		if !unlocked {
			return fmt.Errorf("not every reacquired API traffic shared lock was held")
		}
		g.sharedHeld = false
		return nil
	}

	// Acquiring the shared locks may have waited behind a newer restore. Read
	// all durable state again while those locks prevent another restore from
	// replacing the database, then reconcile local state before requests open.
	state, err := readDurableMaintenanceState(db)
	if err != nil {
		return durableMaintenanceState{}, false, errors.Join(
			fmt.Errorf("revalidate durable maintenance state: %w", err),
			releaseShared(),
		)
	}
	if state.active {
		maintenanceMode.Store(true)
		return state, false, releaseShared()
	}

	version := maintenanceVersion(state.updatedAt)
	completedBetweenPolls := previousVersion != 0 && version != 0 && version != previousVersion
	if err := g.revalidateBeforeReopen(ctx, previousActive || completedBetweenPolls); err != nil {
		maintenanceMode.Store(true)
		return state, false, errors.Join(err, releaseShared())
	}

	g.draining = false
	maintenanceMode.Store(false)
	g.requests.Unlock()
	return state, true, nil
}

func unlockSharedTraffic(ctx context.Context, connection *sql.Conn) (bool, error) {
	unlockCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var unlocked bool
	err := connection.QueryRowContext(unlockCtx, "SELECT pg_advisory_unlock_shared($1)", maintenanceTrafficAdvisoryLock).Scan(&unlocked)
	return unlocked, err
}

func unlockSharedTrafficConnections(ctx context.Context, connections []*sql.Conn) (bool, error) {
	allUnlocked := true
	var unlockErrors []error
	for index, connection := range connections {
		if connection == nil {
			allUnlocked = false
			continue
		}
		unlocked, err := unlockSharedTraffic(ctx, connection)
		if err != nil {
			unlockErrors = append(unlockErrors, fmt.Errorf("unlock API traffic connection %d: %w", index+1, err))
			allUnlocked = false
			continue
		}
		if !unlocked {
			allUnlocked = false
		}
	}
	return allUnlocked, errors.Join(unlockErrors...)
}

func closeAPITrafficConnections(connections []*sql.Conn, sharedHeld bool) error {
	var closeErrors []error
	if sharedHeld {
		unlocked, err := unlockSharedTrafficConnections(context.Background(), connections)
		if err != nil {
			closeErrors = append(closeErrors, err)
		} else if !unlocked {
			closeErrors = append(closeErrors, fmt.Errorf("not every API traffic shared lock was held"))
		}
	}
	for index, connection := range connections {
		if connection == nil {
			continue
		}
		if err := connection.Close(); err != nil {
			closeErrors = append(closeErrors, fmt.Errorf("close API traffic connection %d: %w", index+1, err))
		}
	}
	return errors.Join(closeErrors...)
}

// HoldRestoreTrafficBarrier waits until every process has observed maintenance
// and drained its in-flight API and background work. The exclusive session lock
// remains held until the returned release function is called.
func HoldRestoreTrafficBarrier(ctx context.Context, db *gorm.DB) (func(), error) {
	if db == nil {
		return nil, fmt.Errorf("restore traffic coordination database is unavailable")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}
	connection, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := connection.ExecContext(ctx, "SELECT pg_advisory_lock($1)", maintenanceTrafficAdvisoryLock); err != nil {
		_ = connection.Close()
		return nil, err
	}
	return func() {
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = connection.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", maintenanceTrafficAdvisoryLock)
		_ = connection.Close()
	}, nil
}

func StartMaintenanceWatcher(ctx context.Context, getDB func() *gorm.DB) {
	if db := getDB(); db != nil {
		_ = RefreshMaintenanceState(db)
	}
	ticker := time.NewTicker(maintenanceWatcherSafetyInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-maintenanceWake:
		case <-ticker.C:
		}
		var refreshErr error
		if db := getDB(); db != nil {
			refreshErr = RefreshMaintenanceState(db)
		}
		// Poll every second while drained or while state cannot be applied, so
		// resuming never depends on a notification. Normal operation relies on
		// notifications and the slower safety interval.
		if refreshErr != nil || IsMaintenanceMode() {
			ticker.Reset(time.Second)
		} else {
			ticker.Reset(maintenanceWatcherSafetyInterval)
		}
	}
}

func RefreshMaintenanceState(db *gorm.DB) error {
	state, err := readDurableMaintenanceState(db)
	if err != nil {
		return err
	}
	return applyMaintenanceState(db, state)
}

// readDurableMaintenanceState returns a fresh snapshot of every durable signal
// that keeps this process drained. A caller preparing to reopen work must call
// it while holding the shared traffic locks.
func readDurableMaintenanceState(db *gorm.DB) (durableMaintenanceState, error) {
	var state models.InstanceState
	stateErr := db.First(&state, "id = ?", instanceStateID).Error
	if stateErr != nil && !errors.Is(stateErr, gorm.ErrRecordNotFound) {
		return durableMaintenanceState{}, stateErr
	}
	// Stored before the caller can let work resume.
	instancePaused.Store(state.BackgroundPausedAt != nil)

	recoveryRequired, recoveryUpdatedAt, err := maintenanceRecoveryState(db)
	if err != nil {
		return durableMaintenanceState{}, err
	}
	if recoveryRequired {
		return durableMaintenanceState{active: true, updatedAt: recoveryUpdatedAt}, nil
	}

	locked, err := maintenanceLockHeld(db)
	if err != nil {
		return durableMaintenanceState{}, err
	}
	if locked {
		return durableMaintenanceState{active: true}, nil
	}
	if stateErr != nil {
		return durableMaintenanceState{}, nil
	}
	active := state.MaintenanceMode && (state.MaintenanceLeaseExpiresAt == nil || state.MaintenanceLeaseExpiresAt.After(time.Now().UTC()))
	return durableMaintenanceState{active: active, updatedAt: state.UpdatedAt}, nil
}

// BlockMaintenanceForRecovery records an expiry-free marker in the operational
// table that WalnutCMS excludes from database dumps. Writing it before
// pg_restore makes recovery crash-safe even though the application tables are
// replaced. Every process remains drained until shared initialization clears
// the marker.
func BlockMaintenanceForRecovery(db *gorm.DB, owner, reason string) error {
	if db == nil {
		return fmt.Errorf("maintenance recovery database is unavailable")
	}
	now := time.Now().UTC()
	state := models.RestoreRecoveryState{
		ID: restoreRecoveryStateID, RecoveryRequired: true, Reason: reason,
		Owner: owner, UpdatedAt: now,
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		// The marker must reach durable WAL before pg_restore can commit. Force
		// this one transaction synchronous even if an operator configured
		// synchronous_commit=off for ordinary application writes.
		if err := tx.Exec("SET LOCAL synchronous_commit = on").Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"recovery_required": true, "reason": reason, "owner": owner, "updated_at": now,
			}),
		}).Create(&state).Error
	})
	if err == nil {
		maintenanceMode.Store(true)
		announceMaintenanceChange(db)
	}
	return err
}

// announceMaintenanceChange wakes every watcher after a committed change.
// Watchers also poll, so a failed notification only delays them.
func announceMaintenanceChange(db *gorm.DB) {
	if err := NotifyMaintenanceChanged(db); err != nil {
		slog.Warn("Failed to announce maintenance state change; watchers will poll", "error", err)
	}
}

// ClearMaintenanceRecovery removes only the restore-external recovery block.
// Active renewable operation leases are stored separately and are never
// cleared by startup initialization.
func ClearMaintenanceRecovery(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("maintenance recovery database is unavailable")
	}
	now := time.Now().UTC()
	err := db.Model(&models.RestoreRecoveryState{}).
		Where("id = ? AND recovery_required = ?", restoreRecoveryStateID, true).
		Updates(map[string]interface{}{
			"recovery_required": false, "reason": "", "owner": "", "updated_at": now,
		}).Error
	if err == nil {
		announceMaintenanceChange(db)
	}
	return err
}

// ClearMaintenanceRecoveryForOwner prevents one operation from reopening work
// while another operation owns the durable recovery block.
func ClearMaintenanceRecoveryForOwner(db *gorm.DB, owner string) error {
	if db == nil || owner == "" {
		return fmt.Errorf("maintenance recovery database and owner are required")
	}
	now := time.Now().UTC()
	result := db.Model(&models.RestoreRecoveryState{}).
		Where("id = ? AND recovery_required = ? AND owner = ?", restoreRecoveryStateID, true, owner).
		Updates(map[string]interface{}{
			"recovery_required": false, "reason": "", "owner": "", "updated_at": now,
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return fmt.Errorf("maintenance recovery marker is not owned by %s", owner)
	}
	announceMaintenanceChange(db)
	return nil
}

// Startup reconciliation may complete a database restore, but it must never
// release a rollback or deployment transition's controller-owned marker.
func ClearRestoreMaintenanceRecovery(db *gorm.DB) error {
	if db == nil {
		return fmt.Errorf("maintenance recovery database is unavailable")
	}
	now := time.Now().UTC()
	err := db.Model(&models.RestoreRecoveryState{}).
		Where("id = ? AND recovery_required = ? AND owner LIKE ?", restoreRecoveryStateID, true, "restore-recovery:%").
		Updates(map[string]interface{}{
			"recovery_required": false, "reason": "", "owner": "", "updated_at": now,
		}).Error
	if err == nil {
		announceMaintenanceChange(db)
	}
	return err
}

func maintenanceRecoveryRequired(db *gorm.DB) (bool, error) {
	required, _, err := maintenanceRecoveryState(db)
	return required, err
}

func maintenanceRecoveryState(db *gorm.DB) (bool, time.Time, error) {
	var state models.RestoreRecoveryState
	err := db.Select("recovery_required", "updated_at").First(&state, "id = ?", restoreRecoveryStateID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, time.Time{}, nil
	}
	if err != nil {
		return false, time.Time{}, err
	}
	return state.RecoveryRequired, state.UpdatedAt, nil
}

// applyMaintenanceState reloads process-local settings before an API process
// leaves maintenance. The traffic gate repeats the durable-state read after it
// reacquires its shared locks, covering both a fast restore between watcher
// ticks and a restore that began while this process was trying to resume.
func applyMaintenanceState(db *gorm.DB, state durableMaintenanceState) error {
	if state.active {
		maintenanceMode.Store(true)
		if gate := currentAPITrafficGate(); gate != nil {
			if err := gate.drain(context.Background()); err != nil {
				return fmt.Errorf("drain process work for maintenance: %w", err)
			}
		}
		if !state.updatedAt.IsZero() {
			maintenanceStateVersion.Store(maintenanceVersion(state.updatedAt))
		}
		return nil
	}

	previousActive := maintenanceMode.Load()
	previousVersion := maintenanceStateVersion.Load()
	if gate := currentAPITrafficGate(); gate != nil {
		freshState, resumed, err := gate.resume(
			context.Background(), db, state, previousActive, previousVersion,
		)
		if err != nil {
			maintenanceMode.Store(true)
			return fmt.Errorf("resume process work after maintenance: %w", err)
		}
		if !resumed {
			if !freshState.updatedAt.IsZero() {
				maintenanceStateVersion.Store(maintenanceVersion(freshState.updatedAt))
			}
			maintenanceMode.Store(true)
			return nil
		}
		maintenanceStateVersion.Store(maintenanceVersion(freshState.updatedAt))
		return nil
	}

	version := maintenanceVersion(state.updatedAt)
	completedBetweenPolls := previousVersion != 0 && version != 0 && version != previousVersion
	if previousActive || completedBetweenPolls {
		if err := GetSettings().Reload(); err != nil {
			maintenanceMode.Store(true)
			return fmt.Errorf("reload settings before leaving maintenance: %w", err)
		}
	}
	maintenanceMode.Store(false)
	maintenanceStateVersion.Store(version)
	return nil
}

func maintenanceVersion(updatedAt time.Time) int64 {
	if updatedAt.IsZero() {
		return 0
	}
	return updatedAt.UTC().UnixNano()
}

// maintenanceLockHeld observes the PostgreSQL advisory lock without trying to
// acquire it. Advisory locks live outside the application schema, so this
// remains authoritative while pg_restore drops and recreates instance_states.
func maintenanceLockHeld(db *gorm.DB) (bool, error) {
	locked := false
	err := db.Raw(`SELECT EXISTS (
		SELECT 1
		FROM pg_locks
		WHERE locktype = 'advisory'
		  AND granted
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND classid = (((?::bigint >> 32) & 4294967295)::oid)
		  AND objid = ((?::bigint & 4294967295)::oid)
		  AND objsubid = 1
	)`, maintenanceAdvisoryLock, maintenanceAdvisoryLock).Scan(&locked).Error
	return locked, err
}

// HoldMaintenanceLease publishes restore maintenance to every process and
// renews it until release is called or the parent context ends.
func HoldMaintenanceLease(ctx context.Context, db *gorm.DB, owner, reason string) (context.Context, func(), error) {
	leaseCtx, cancel := context.WithCancel(ctx)
	sqlDB, err := db.DB()
	if err != nil {
		cancel()
		return nil, nil, err
	}
	leaseConn, err := sqlDB.Conn(leaseCtx)
	if err != nil {
		cancel()
		return nil, nil, err
	}
	releaseLock := func() {
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = leaseConn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", maintenanceAdvisoryLock)
		_ = leaseConn.Close()
	}
	var acquired bool
	if err := leaseConn.QueryRowContext(leaseCtx, "SELECT pg_try_advisory_lock($1)", maintenanceAdvisoryLock).Scan(&acquired); err != nil {
		releaseLock()
		cancel()
		return nil, nil, err
	}
	if !acquired {
		releaseLock()
		cancel()
		return nil, nil, fmt.Errorf("maintenance lease is already held")
	}
	recoveryRequired, err := maintenanceRecoveryRequired(db)
	if err != nil {
		releaseLock()
		cancel()
		return nil, nil, fmt.Errorf("check maintenance recovery state: %w", err)
	}
	if recoveryRequired {
		releaseLock()
		cancel()
		return nil, nil, ErrMaintenanceRecoveryRequired
	}

	write := func(active bool) error {
		if active {
			blocked, blockedErr := maintenanceRecoveryRequired(db)
			if blockedErr != nil {
				return blockedErr
			}
			if blocked {
				return nil
			}
		}
		now := time.Now().UTC()
		state := models.InstanceState{
			ID: instanceStateID, MaintenanceMode: active, MaintenanceReason: reason,
			MaintenanceOwner: owner, UpdatedAt: now,
		}
		if active {
			expires := now.Add(maintenanceLeaseDuration)
			state.MaintenanceLeaseExpiresAt = &expires
		} else {
			state.MaintenanceReason = ""
			state.MaintenanceOwner = ""
		}
		return db.Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "id"}},
			DoUpdates: clause.Assignments(map[string]interface{}{
				"maintenance_mode": active, "maintenance_reason": state.MaintenanceReason,
				"maintenance_owner": state.MaintenanceOwner, "maintenance_lease_expires_at": state.MaintenanceLeaseExpiresAt,
				"updated_at": now,
			}),
		}).Create(&state).Error
	}
	if err := write(true); err != nil {
		releaseLock()
		cancel()
		return nil, nil, err
	}
	maintenanceMode.Store(true)
	announceMaintenanceChange(db)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(maintenanceLeaseRefresh)
		defer ticker.Stop()
		lastSuccess := time.Now()
		for {
			select {
			case <-leaseCtx.Done():
				return
			case <-ticker.C:
				if err := write(true); err != nil {
					// A restore briefly drops and recreates application tables.
					// Tolerate a transient renewal failure, but cancel the restore
					// before the last successfully published lease can expire.
					if time.Since(lastSuccess) >= maintenanceLeaseFailureWindow {
						cancel()
						return
					}
					continue
				}
				lastSuccess = time.Now()
			}
		}
	}()
	return leaseCtx, func() {
		cancel()
		<-done
		// Upsert an inactive marker even when the restore replaced the state row.
		// Replicas compare its timestamp to detect restores completed between
		// watcher polls and reload their process-local settings before serving. A
		// durable recovery block has no expiry and must never be cleared here.
		blocked, blockErr := maintenanceRecoveryRequired(db)
		if blockErr == nil && !blocked {
			_ = write(false)
		}
		releaseLock()
		announceMaintenanceChange(db)
		if blockErr == nil && !blocked {
			maintenanceMode.Store(false)
		}
	}, nil
}
