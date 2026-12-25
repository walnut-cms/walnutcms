package integration

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"gorm.io/gorm"
)

func TestMaintenanceRecoveryBlockSurvivesLeaseRelease(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	_, release, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "restore:test", "database restore in progress",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	if err := services.BlockMaintenanceForRecovery(
		env.DB,
		"restore-recovery:test",
		"post-restore initialization failed",
	); err != nil {
		release()
		t.Fatalf("block maintenance for recovery: %v", err)
	}
	release()

	// Simulate pg_restore replacing the application-owned maintenance row. The
	// restore recovery marker is a separate dump-excluded table and must remain
	// authoritative after the advisory lease is released.
	if err := env.DB.Delete(&models.InstanceState{}, "id = ?", "global").Error; err != nil {
		t.Fatalf("replace application maintenance state: %v", err)
	}
	var state models.RestoreRecoveryState
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatalf("load restore-external recovery state: %v", err)
	}
	if !state.RecoveryRequired {
		t.Fatal("restore-external recovery state was cleared with the renewable lease")
	}

	services.SetMaintenanceMode(false)
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh durable maintenance state: %v", err)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("process resumed while post-restore recovery was required")
	}

	_, releaseBlocked, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "schema-migration", "database migration in progress",
	)
	if releaseBlocked != nil {
		releaseBlocked()
	}
	if !errors.Is(err, services.ErrMaintenanceRecoveryRequired) {
		t.Fatalf("new maintenance operation error = %v, want recovery-required", err)
	}

	initializationFailure := errors.New("plugin registry is unavailable")
	failingInitializer := services.SharedInitializer{
		EnsureSystemRoles: func(*gorm.DB) error { return nil },
		SyncPlugins:       func() error { return initializationFailure },
	}
	if err := failingInitializer.Run(env.DB, env.DB); !errors.Is(err, initializationFailure) {
		t.Fatalf("failed recovery initialization error = %v, want %v", err, initializationFailure)
	}
	state = models.RestoreRecoveryState{}
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatalf("load recovery state after failed initialization: %v", err)
	}
	if !state.RecoveryRequired {
		t.Fatal("failed initialization cleared restore-external recovery state")
	}

	initializer := services.SharedInitializer{
		EnsureSystemRoles: func(*gorm.DB) error { return nil },
		SyncPlugins:       func() error { return nil },
	}
	if err := initializer.Run(env.DB, env.DB); err != nil {
		t.Fatalf("recover shared initialization: %v", err)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh cleared maintenance state: %v", err)
	}
	if services.IsMaintenanceMode() {
		t.Fatal("process remained in maintenance after successful recovery")
	}
	state = models.RestoreRecoveryState{}
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatalf("load recovery state after successful initialization: %v", err)
	}
	if state.RecoveryRequired {
		t.Fatal("successful initialization did not clear recovery state")
	}
}

func TestStartupDoesNotClearControllerOwnedRollbackRecovery(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	owner := "rollback:test-operation"
	if err := services.BlockMaintenanceForRecovery(env.DB, owner, "rollback verification pending"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = services.ClearMaintenanceRecovery(env.DB)
		// Startup drained this process too, which would refuse the requests of
		// the next test.
		if err := services.RefreshMaintenanceState(env.DB); err != nil {
			t.Errorf("refresh maintenance state: %v", err)
		}
	})
	initializer := services.SharedInitializer{
		EnsureSystemRoles: func(*gorm.DB) error { return nil },
		SyncPlugins:       func() error { return nil },
	}
	if err := initializer.Run(env.DB, env.DB); err != nil {
		t.Fatal(err)
	}
	var state models.RestoreRecoveryState
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatal(err)
	}
	if !state.RecoveryRequired || state.Owner != owner {
		t.Fatalf("startup released controller recovery marker: %+v", state)
	}
	if err := services.ClearMaintenanceRecoveryForOwner(env.DB, "rollback:another-operation"); err == nil {
		t.Fatal("different operation released recovery marker")
	}
	if err := services.ClearMaintenanceRecoveryForOwner(env.DB, owner); err != nil {
		t.Fatal(err)
	}
}

func TestStartupInitializationCannotClearRecoveryWhileRestoreLockIsHeld(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	lockHeld := make(chan struct{})
	releaseLock := make(chan struct{})
	lockDone := make(chan error, 1)
	go func() {
		lockDone <- coordination.WithAdvisoryLock(env.DB, coordination.StartupInitializationLock, func() error {
			if err := services.BlockMaintenanceForRecovery(
				env.DB,
				"restore-recovery:test",
				"test restore in progress",
			); err != nil {
				return err
			}
			close(lockHeld)
			<-releaseLock
			return nil
		})
	}()
	select {
	case <-lockHeld:
	case <-time.After(3 * time.Second):
		t.Fatal("restore did not acquire the startup-initialization lock")
	}
	lockReleased := false
	defer func() {
		if !lockReleased {
			close(releaseLock)
			<-lockDone
		}
	}()

	initializationEntered := make(chan struct{}, 1)
	initializer := services.SharedInitializer{
		EnsureSystemRoles: func(*gorm.DB) error {
			initializationEntered <- struct{}{}
			return nil
		},
		SyncPlugins: func() error { return nil },
	}
	initializationDone := make(chan error, 1)
	go func() { initializationDone <- initializer.Run(env.DB, env.DB) }()

	select {
	case <-initializationEntered:
		t.Fatal("startup initialization entered while restore owned its advisory lock")
	case err := <-initializationDone:
		t.Fatalf("startup initialization returned before restore released its lock: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	var state models.RestoreRecoveryState
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatalf("load recovery marker during restore: %v", err)
	}
	if !state.RecoveryRequired {
		t.Fatal("startup initialization cleared recovery while restore was in progress")
	}

	close(releaseLock)
	lockReleased = true
	if err := <-lockDone; err != nil {
		t.Fatalf("release restore initialization lock: %v", err)
	}
	select {
	case err := <-initializationDone:
		if err != nil {
			t.Fatalf("run startup initialization after restore: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startup initialization did not resume after restore released its lock")
	}
	state = models.RestoreRecoveryState{}
	if err := env.DB.First(&state, "id = ?", "global").Error; err != nil {
		t.Fatalf("load recovery marker after startup initialization: %v", err)
	}
	if state.RecoveryRequired {
		t.Fatal("successful serialized startup initialization did not clear recovery")
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh maintenance after serialized initialization: %v", err)
	}
}

func TestMaintenanceAdvisoryLockSurvivesStateTableReplacement(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)
	_, release, err := services.HoldMaintenanceLease(context.Background(), env.DB, "test-restore", "test restore")
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	released := false
	t.Cleanup(func() {
		if !released {
			release()
		}
	})

	if err := env.DB.Delete(&models.InstanceState{}, "id = ?", "global").Error; err != nil {
		t.Fatalf("remove maintenance state row: %v", err)
	}
	services.SetMaintenanceMode(false)
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh maintenance state: %v", err)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("expected advisory lock to keep maintenance active without the state row")
	}

	release()
	released = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh maintenance state after release: %v", err)
	}
	if services.IsMaintenanceMode() {
		t.Fatal("expected maintenance mode to clear after advisory lock release")
	}
}

func TestMaintenanceCompletionReloadsSettingsMissedBetweenPolls(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	initialState := models.InstanceState{ID: "global", UpdatedAt: time.Now().UTC().Add(-time.Minute)}
	if err := env.DB.Create(&initialState).Error; err != nil {
		t.Fatalf("create initial maintenance state: %v", err)
	}
	if err := env.DB.Create(&models.Setting{
		Key: "site_name", Value: models.JSONValue{Data: "Before restore"},
	}).Error; err != nil {
		t.Fatalf("create initial setting: %v", err)
	}
	services.ResetSettingsForTests()
	settings := services.GetSettings()
	if got := settings.GetSiteName(); got != "Before restore" {
		t.Fatalf("initial cached site name = %q", got)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("record initial maintenance marker: %v", err)
	}

	if err := env.DB.Model(&models.Setting{}).Where("key = ?", "site_name").
		Update("value", models.JSONValue{Data: "After restore"}).Error; err != nil {
		t.Fatalf("replace restored setting: %v", err)
	}
	if err := env.DB.Model(&models.InstanceState{}).Where("id = ?", "global").
		Updates(map[string]interface{}{
			"maintenance_mode": false,
			"updated_at":       time.Now().UTC(),
		}).Error; err != nil {
		t.Fatalf("publish completed restore marker: %v", err)
	}

	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("refresh completed maintenance state: %v", err)
	}
	if got := settings.GetSiteName(); got != "After restore" {
		t.Fatalf("cached site name after restore = %q, want %q", got, "After restore")
	}
}

func TestMaintenanceResumeFlushesCachedPublicResponses(t *testing.T) {
	env, fixtures := setupSeed(t)
	if err := env.DB.Model(&models.Site{}).Where("id = ?", fixtures.Site.ID).
		Update("api_access_mode", string(models.APIAccessPublic)).Error; err != nil {
		t.Fatalf("make fixture site public: %v", err)
	}

	path := "/api/v1/site-1/content/article"
	first := env.Request(t, http.MethodGet, path, nil, nil)
	if first.Code != http.StatusOK || first.Header().Get("X-Cache") != "MISS" {
		t.Fatalf("initial public response = %d, cache %q: %s", first.Code, first.Header().Get("X-Cache"), first.Body.String())
	}
	stale := env.Request(t, http.MethodGet, path, nil, nil)
	if stale.Header().Get("X-Cache") != "HIT" || !strings.Contains(stale.Body.String(), "Hello World") {
		t.Fatalf("expected cached fixture response, cache %q: %s", stale.Header().Get("X-Cache"), stale.Body.String())
	}

	var version models.ContentVersion
	if err := env.DB.First(&version, "id = ?", fixtures.ArticleEntry.PublishedVersionID).Error; err != nil {
		t.Fatalf("load published content version: %v", err)
	}
	version.Document["title"] = "After restore"
	if err := env.DB.Model(&version).Update("document", version.Document).Error; err != nil {
		t.Fatalf("replace published content as restore would: %v", err)
	}

	cache := middleware.GetCache()
	if cache == nil {
		t.Fatal("response cache is not initialized")
	}
	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, func(context.Context) error {
		cache.Flush()
		return nil
	})
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	_, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-cache-flush", "test restored response cache",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("drain process for restore: %v", err)
	}
	releaseMaintenance()
	maintenanceReleased = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume process after restore: %v", err)
	}

	fresh := env.Request(t, http.MethodGet, path, nil, nil)
	if fresh.Code != http.StatusOK || fresh.Header().Get("X-Cache") != "MISS" || !strings.Contains(fresh.Body.String(), "After restore") {
		t.Fatalf("post-restore response = %d, cache %q: %s", fresh.Code, fresh.Header().Get("X-Cache"), fresh.Body.String())
	}
}

func TestRestoreTrafficBarrierWaitsForProcessWorkDrain(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	leaveWork := services.EnterMaintenanceWork()
	workOpen := true
	defer func() {
		if workOpen {
			leaveWork()
		}
	}()

	maintenanceCtx, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-drain", "test request drain",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()

	barrierAcquired := make(chan func(), 1)
	barrierErrors := make(chan error, 1)
	go func() {
		release, barrierErr := services.HoldRestoreTrafficBarrier(maintenanceCtx, env.DB)
		if barrierErr != nil {
			barrierErrors <- barrierErr
			return
		}
		barrierAcquired <- release
	}()

	select {
	case release := <-barrierAcquired:
		release()
		t.Fatal("restore barrier acquired before the in-flight worker operation drained")
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore traffic barrier: %v", barrierErr)
	case <-time.After(150 * time.Millisecond):
	}

	leaveWork()
	workOpen = false
	if err := <-refreshDone; err != nil {
		t.Fatalf("drain process work: %v", err)
	}

	var releaseTraffic func()
	select {
	case releaseTraffic = <-barrierAcquired:
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore traffic barrier after drain: %v", barrierErr)
	case <-time.After(3 * time.Second):
		t.Fatal("restore barrier did not acquire after the worker operation drained")
	}
	releaseTraffic()
	releaseMaintenance()
	maintenanceReleased = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume process work after restore: %v", err)
	}
}

func TestMaintenanceGuardRejectsNewRequestsWhileDrainWaits(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	leaveRequest, admitted := services.TryEnterAPIRequest()
	if !admitted {
		t.Fatal("initial API request was unexpectedly rejected")
	}
	requestOpen := true
	defer func() {
		if requestOpen {
			leaveRequest()
		}
	}()

	_, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-api-rejection", "test API request rejection",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()
	deadline := time.Now().Add(3 * time.Second)
	for !services.IsMaintenanceMode() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("process did not enter maintenance while the original request was open")
	}

	handlerCalled := false
	handler := middleware.MaintenanceGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		handlerCalled = true
	}))
	response := httptest.NewRecorder()
	rejected := make(chan struct{})
	go func() {
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/v1/content", nil))
		close(rejected)
	}()
	select {
	case <-rejected:
	case <-time.After(time.Second):
		t.Fatal("new API request queued behind the maintenance drain instead of being rejected")
	}
	if handlerCalled {
		t.Fatal("API handler ran while the process was draining")
	}
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("maintenance response status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	select {
	case refreshErr := <-refreshDone:
		t.Fatalf("maintenance drain completed before its admitted request exited: %v", refreshErr)
	default:
	}

	leaveRequest()
	requestOpen = false
	select {
	case refreshErr := <-refreshDone:
		if refreshErr != nil {
			t.Fatalf("drain process after admitted request exited: %v", refreshErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("maintenance drain remained blocked after the admitted request exited")
	}

	releaseMaintenance()
	maintenanceReleased = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume process after API rejection test: %v", err)
	}
}

func TestMigrationMaintenanceDrainsWorkerWork(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	leaveWork := services.EnterMaintenanceWork()
	workOpen := true
	defer func() {
		if workOpen {
			leaveWork()
		}
	}()

	migrationDone := make(chan error, 1)
	go func() {
		migrationDone <- services.RunMigrationsWithMaintenance(context.Background(), services.GetConfig())
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !services.IsMaintenanceMode() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("migration did not publish maintenance")
	}

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()
	select {
	case migrationErr := <-migrationDone:
		t.Fatalf("migration completed before worker work drained: %v", migrationErr)
	case <-time.After(150 * time.Millisecond):
	}

	leaveWork()
	workOpen = false
	if err := <-refreshDone; err != nil {
		t.Fatalf("drain worker work for migration: %v", err)
	}
	select {
	case migrationErr := <-migrationDone:
		if migrationErr != nil {
			t.Fatalf("run drained migration: %v", migrationErr)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("migration did not complete after worker work drained")
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume work after migration: %v", err)
	}
}

func TestMaintenanceReconcilesProcessStateBeforeResumingWork(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	resumeStarted := make(chan struct{}, 1)
	allowResume := make(chan struct{})
	resumeAllowed := false
	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, func(ctx context.Context) error {
		select {
		case resumeStarted <- struct{}{}:
		default:
		}
		select {
		case <-allowResume:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()
	defer func() {
		if !resumeAllowed {
			close(allowResume)
		}
	}()

	_, releaseMaintenance, err := services.HoldMaintenanceLease(context.Background(), env.DB, "test-reconcile", "test process reconciliation")
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("drain process work: %v", err)
	}
	releaseMaintenance()
	maintenanceReleased = true

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()
	select {
	case <-resumeStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("process reconciliation did not start")
	}

	workEntered := make(chan struct{})
	go func() {
		leaveWork := services.EnterMaintenanceWork()
		close(workEntered)
		leaveWork()
	}()
	select {
	case <-workEntered:
		t.Fatal("process work resumed before reconciliation completed")
	case <-time.After(150 * time.Millisecond):
	}

	close(allowResume)
	resumeAllowed = true
	select {
	case err := <-refreshDone:
		if err != nil {
			t.Fatalf("resume process work: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("process work did not resume after reconciliation")
	}
	select {
	case <-workEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("new process work remained blocked after reconciliation")
	}
}

func TestMaintenanceResumeRevalidatesRecoveryAfterTrafficLockWait(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	_, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "first-restore", "first restore",
	)
	if err != nil {
		t.Fatalf("hold first maintenance lease: %v", err)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		releaseMaintenance()
		t.Fatalf("drain process work for first restore: %v", err)
	}
	releaseMaintenance()

	releaseSecondBarrier, err := services.HoldRestoreTrafficBarrier(context.Background(), env.DB)
	if err != nil {
		t.Fatalf("hold second restore traffic barrier: %v", err)
	}
	barrierReleased := false
	defer func() {
		if !barrierReleased {
			releaseSecondBarrier()
		}
	}()

	resumeDone := make(chan error, 1)
	go func() { resumeDone <- services.RefreshMaintenanceState(env.DB) }()
	waitForPendingAPITrafficGateLock(t, env)
	select {
	case resumeErr := <-resumeDone:
		t.Fatalf("stale resume did not wait for the second restore barrier: %v", resumeErr)
	default:
	}

	if err := services.BlockMaintenanceForRecovery(
		env.DB, "second-restore-recovery", "second restore initialization failed",
	); err != nil {
		t.Fatalf("persist second restore recovery marker: %v", err)
	}
	recoveryCleared := false
	defer func() {
		if !recoveryCleared {
			_ = services.ClearMaintenanceRecovery(env.DB)
		}
	}()
	releaseSecondBarrier()
	barrierReleased = true

	select {
	case resumeErr := <-resumeDone:
		if resumeErr != nil {
			t.Fatalf("revalidate stale resume: %v", resumeErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("stale resume remained blocked after the second restore released its barrier")
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("stale resume reopened requests despite the new recovery marker")
	}

	workEntered := make(chan struct{}, 1)
	go func() {
		leaveWork := services.EnterMaintenanceWork()
		workEntered <- struct{}{}
		leaveWork()
	}()
	select {
	case <-workEntered:
		t.Fatal("process work reopened while second restore recovery was required")
	case <-time.After(150 * time.Millisecond):
	}

	if err := services.ClearMaintenanceRecovery(env.DB); err != nil {
		t.Fatalf("clear second restore recovery marker: %v", err)
	}
	recoveryCleared = true
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume after clearing second restore recovery: %v", err)
	}
	if services.IsMaintenanceMode() {
		t.Fatal("process remained in maintenance after recovery was cleared")
	}
	select {
	case <-workEntered:
	case <-time.After(3 * time.Second):
		t.Fatal("process work remained blocked after recovery was cleared")
	}
}

func TestMaintenanceKeepsOldBinaryDrainedForNewSchema(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	closeGate, _, err := services.InitializeMaintenanceWorkGate(context.Background(), env.DB, nil)
	if err != nil {
		t.Fatalf("initialize maintenance work gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close maintenance work gate: %v", err)
		}
	}()

	_, releaseMaintenance, err := services.HoldMaintenanceLease(context.Background(), env.DB, "test-schema-upgrade", "test schema upgrade")
	if err != nil {
		t.Fatalf("hold migration maintenance: %v", err)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		releaseMaintenance()
		t.Fatalf("drain work for migration: %v", err)
	}

	var migration struct {
		Version uint
		Dirty   bool
	}
	if err := env.DB.Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&migration).Error; err != nil {
		releaseMaintenance()
		t.Fatalf("read migration version: %v", err)
	}
	if err := env.DB.Exec("UPDATE schema_migrations SET version = ?", migration.Version+1).Error; err != nil {
		releaseMaintenance()
		t.Fatalf("simulate newer schema: %v", err)
	}
	t.Cleanup(func() {
		_ = env.DB.Exec("UPDATE schema_migrations SET version = ?, dirty = ?", migration.Version, migration.Dirty).Error
	})

	releaseMaintenance()
	err = services.RefreshMaintenanceState(env.DB)
	if err == nil || !strings.Contains(err.Error(), "keep process drained for incompatible schema") {
		t.Fatalf("newer schema resume error = %v", err)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("old binary resumed after a newer schema was installed")
	}

	if err := env.DB.Exec("UPDATE schema_migrations SET version = ?, dirty = ?", migration.Version, migration.Dirty).Error; err != nil {
		t.Fatalf("restore migration version: %v", err)
	}
	if err := services.RefreshMaintenanceState(env.DB); err != nil {
		t.Fatalf("resume after restoring compatible schema: %v", err)
	}
	if services.IsMaintenanceMode() {
		t.Fatal("process remained drained after schema compatibility was restored")
	}
}

func TestAPITrafficGateFailsClosedWhenSessionLockIsLost(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closeGate, gateLost, err := services.InitializeMaintenanceWorkGate(ctx, env.DB, nil)
	if err != nil {
		t.Fatalf("initialize API traffic gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close failed API traffic gate: %v", err)
		}
	}()
	select {
	case gateErr := <-gateLost:
		t.Fatalf("healthy API traffic gate failed its heartbeat: %v", gateErr)
	case <-time.After(1500 * time.Millisecond):
	}

	terminateAPITrafficGateSession(t, env)

	select {
	case gateErr := <-gateLost:
		if gateErr == nil {
			t.Fatal("expected the traffic gate monitor to report its lost session")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("traffic gate did not detect its lost session")
	}

	services.SetMaintenanceMode(false)
	if !services.IsMaintenanceMode() {
		t.Fatal("expected a lost traffic gate to keep readiness failed closed")
	}
	handlerCalled := false
	handler := middleware.MaintenanceGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		handlerCalled = true
	}))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if handlerCalled {
		t.Fatal("API handler ran after the traffic coordination lock was lost")
	}
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("maintenance response status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
}

func TestAPITrafficGateRecoversInPlaceAfterSessionLoss(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closeGate, gateLost, err := services.InitializeMaintenanceWorkGate(ctx, env.DB, nil)
	if err != nil {
		t.Fatalf("initialize API traffic gate: %v", err)
	}
	gateClosed := false
	defer func() {
		if !gateClosed {
			if err := closeGate(); err != nil {
				t.Errorf("close API traffic gate: %v", err)
			}
		}
	}()
	services.SetMaintenanceMode(false)

	terminateAPITrafficGateSession(t, env)
	select {
	case <-gateLost:
	case <-time.After(5 * time.Second):
		t.Fatal("traffic gate did not detect its lost session")
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("expected the process to drain while its coordination sessions are lost")
	}

	deadline := time.Now().Add(10 * time.Second)
	for services.IsMaintenanceMode() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if services.IsMaintenanceMode() {
		t.Fatal("traffic gate did not re-establish its sessions and reopen work")
	}
	leave, admitted := services.TryEnterAPIRequest()
	if !admitted {
		t.Fatal("API request was rejected after the traffic gate recovered")
	}
	leave()

	// The recovered gate holds the shared locks again, so a restore barrier
	// waits until this process releases them.
	barrierCtx, cancelBarrier := context.WithCancel(context.Background())
	defer cancelBarrier()
	barrierAcquired := make(chan func(), 1)
	barrierErrors := make(chan error, 1)
	go func() {
		release, barrierErr := services.HoldRestoreTrafficBarrier(barrierCtx, env.DB)
		if barrierErr != nil {
			barrierErrors <- barrierErr
			return
		}
		barrierAcquired <- release
	}()
	select {
	case release := <-barrierAcquired:
		release()
		t.Fatal("restore barrier acquired while the recovered gate should hold its shared locks")
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier: %v", barrierErr)
	case <-time.After(300 * time.Millisecond):
	}

	gateClosed = true
	if err := closeGate(); err != nil {
		t.Fatalf("close recovered API traffic gate: %v", err)
	}
	select {
	case release := <-barrierAcquired:
		release()
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier after closing the gate: %v", barrierErr)
	case <-time.After(5 * time.Second):
		t.Fatal("restore barrier was not acquired after the recovered gate closed")
	}
}

// A maintenance drain that arrives while recovery is still reconciling must
// not release the recovered shared locks, or a restore could replace the
// database underneath the reconciliation.
func TestAPITrafficGateRecoveryKeepsLocksUntilRevalidationFinishes(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	reconciling := make(chan struct{}, 1)
	finishReconcile := make(chan struct{})
	beforeResume := func(context.Context) error {
		select {
		case reconciling <- struct{}{}:
		default:
		}
		<-finishReconcile
		return nil
	}
	reconcileReleased := false
	releaseReconcile := func() {
		if !reconcileReleased {
			reconcileReleased = true
			close(finishReconcile)
		}
	}
	defer releaseReconcile()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closeGate, gateLost, err := services.InitializeMaintenanceWorkGate(ctx, env.DB, beforeResume)
	if err != nil {
		t.Fatalf("initialize API traffic gate: %v", err)
	}
	defer func() {
		releaseReconcile()
		if err := closeGate(); err != nil {
			t.Errorf("close API traffic gate: %v", err)
		}
	}()
	services.SetMaintenanceMode(false)

	terminateAPITrafficGateSession(t, env)
	select {
	case <-gateLost:
	case <-time.After(5 * time.Second):
		t.Fatal("traffic gate did not detect its lost session")
	}
	select {
	case <-reconciling:
	case <-time.After(10 * time.Second):
		t.Fatal("traffic gate recovery did not reach reconciliation")
	}

	_, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-recovery-drain", "test drain during recovery",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	defer releaseMaintenance()
	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()

	barrierCtx, cancelBarrier := context.WithCancel(context.Background())
	defer cancelBarrier()
	barrierAcquired := make(chan func(), 1)
	barrierErrors := make(chan error, 1)
	go func() {
		release, barrierErr := services.HoldRestoreTrafficBarrier(barrierCtx, env.DB)
		if barrierErr != nil {
			barrierErrors <- barrierErr
			return
		}
		barrierAcquired <- release
	}()
	select {
	case release := <-barrierAcquired:
		release()
		t.Fatal("restore barrier acquired while recovery was still reconciling")
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier: %v", barrierErr)
	case <-time.After(300 * time.Millisecond):
	}

	releaseReconcile()
	select {
	case refreshErr := <-refreshDone:
		if refreshErr != nil {
			t.Fatalf("drain after recovery: %v", refreshErr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("maintenance drain did not finish after recovery")
	}
	select {
	case release := <-barrierAcquired:
		release()
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier after drain: %v", barrierErr)
	case <-time.After(5 * time.Second):
		t.Fatal("restore barrier was not acquired after the recovered gate drained")
	}
}

func TestAPITrafficGateMonitorsLockWhileRequestDrainWaits(t *testing.T) {
	env := testsupport.Setup(t)
	env.Reset(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	closeGate, gateLost, err := services.InitializeMaintenanceWorkGate(ctx, env.DB, nil)
	if err != nil {
		t.Fatalf("initialize API traffic gate: %v", err)
	}
	defer func() {
		if err := closeGate(); err != nil {
			t.Errorf("close failed API traffic gate: %v", err)
		}
	}()

	leaveRequest, admitted := services.TryEnterAPIRequest()
	if !admitted {
		t.Fatal("initial API request was unexpectedly rejected")
	}
	requestOpen := true
	defer func() {
		if requestOpen {
			leaveRequest()
		}
	}()
	_, releaseMaintenance, err := services.HoldMaintenanceLease(
		context.Background(), env.DB, "test-gate-loss", "test gate loss during drain",
	)
	if err != nil {
		t.Fatalf("hold maintenance lease: %v", err)
	}
	maintenanceReleased := false
	defer func() {
		if !maintenanceReleased {
			releaseMaintenance()
		}
	}()

	refreshDone := make(chan error, 1)
	go func() { refreshDone <- services.RefreshMaintenanceState(env.DB) }()
	select {
	case refreshErr := <-refreshDone:
		t.Fatalf("traffic drain returned before its in-flight request: %v", refreshErr)
	case <-time.After(150 * time.Millisecond):
	}

	services.SetMaintenanceMode(false)
	terminateAPITrafficGateSession(t, env)
	deadline := time.Now().Add(5 * time.Second)
	for !services.IsMaintenanceMode() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if !services.IsMaintenanceMode() {
		t.Fatal("traffic gate heartbeat was blocked behind the pending request drain")
	}

	barrierCtx, cancelBarrier := context.WithCancel(context.Background())
	defer cancelBarrier()
	barrierAcquired := make(chan func(), 1)
	barrierErrors := make(chan error, 1)
	go func() {
		release, barrierErr := services.HoldRestoreTrafficBarrier(barrierCtx, env.DB)
		if barrierErr != nil {
			barrierErrors <- barrierErr
			return
		}
		barrierAcquired <- release
	}()
	select {
	case release := <-barrierAcquired:
		release()
		t.Fatal("restore barrier acquired after one gate session was lost but before the request drained")
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier after gate session loss: %v", barrierErr)
	case <-time.After(200 * time.Millisecond):
	}

	leaveRequest()
	requestOpen = false
	select {
	case gateErr := <-gateLost:
		if gateErr == nil {
			t.Fatal("expected the traffic gate monitor to report its lost session")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("traffic gate did not report its lost session after draining the request")
	}
	select {
	case refreshErr := <-refreshDone:
		if refreshErr == nil {
			t.Fatal("expected the pending traffic drain to fail with its lost session")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("pending traffic drain did not stop after the session was lost")
	}
	select {
	case release := <-barrierAcquired:
		release()
	case barrierErr := <-barrierErrors:
		t.Fatalf("acquire restore barrier after failed gate drained: %v", barrierErr)
	case <-time.After(5 * time.Second):
		t.Fatal("restore barrier remained blocked after the failed API request drained")
	}

	releaseMaintenance()
	maintenanceReleased = true
}

func terminateAPITrafficGateSession(t *testing.T, env *testsupport.TestEnv) {
	t.Helper()
	var terminated bool
	if err := env.DB.Raw(`SELECT pg_terminate_backend(pid)
		FROM pg_locks
		WHERE locktype = 'advisory'
		  AND mode = 'ShareLock'
		  AND granted
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		LIMIT 1`).Scan(&terminated).Error; err != nil {
		t.Fatalf("terminate API traffic gate session: %v", err)
	}
	if !terminated {
		t.Fatal("expected to terminate the API traffic gate session")
	}
}

func waitForPendingAPITrafficGateLock(t *testing.T, env *testsupport.TestEnv) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		if err := env.DB.Raw(`SELECT EXISTS (
			SELECT 1
			FROM pg_locks
			WHERE locktype = 'advisory'
			  AND mode = 'ShareLock'
			  AND NOT granted
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		)`).Scan(&waiting).Error; err != nil {
			t.Fatalf("inspect pending API traffic lock: %v", err)
		}
		if waiting {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the stale resume to reach the restore traffic barrier")
}
