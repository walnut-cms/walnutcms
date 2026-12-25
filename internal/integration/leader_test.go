package integration

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/services"
	"gorm.io/gorm"
)

const (
	testLeaderLock      int64 = 0x57414c4e544c4452 // "WALNTLDR"
	testLeaderFenceLock int64 = 0x57414c4e54464e43 // "WALNTFNC"
)

func TestLeaderTakeoverWaitsForFormerCallbackToStop(t *testing.T) {
	env, _ := setupSeed(t)
	cfg := services.GetConfig()
	firstDB := openLeaderTestPool(t, cfg)
	secondDB := openLeaderTestPool(t, cfg)

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	secondCtx, cancelSecond := context.WithCancel(context.Background())
	firstDone := make(chan struct{})
	secondDone := make(chan struct{})
	oldStarted := make(chan struct{})
	oldCanceled := make(chan struct{})
	allowOldExit := make(chan struct{})
	newStarted := make(chan struct{})
	var oldStartOnce sync.Once
	var oldCancelOnce sync.Once
	var allowOldExitOnce sync.Once
	var newStartOnce sync.Once

	releaseOld := func() { allowOldExitOnce.Do(func() { close(allowOldExit) }) }
	t.Cleanup(func() {
		releaseOld()
		cancelFirst()
		cancelSecond()
		waitForLeaderLoop(t, firstDone, "first")
		waitForLeaderLoop(t, secondDone, "second")
		closeLeaderTestPool(t, firstDB)
		closeLeaderTestPool(t, secondDB)
	})

	go func() {
		defer close(firstDone)
		coordination.RunLeader(firstCtx, firstDB, testLeaderLock, testLeaderFenceLock, func(ctx context.Context) {
			oldStartOnce.Do(func() { close(oldStarted) })
			<-ctx.Done()
			oldCancelOnce.Do(func() { close(oldCanceled) })
			<-allowOldExit
		})
	}()
	select {
	case <-oldStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first leader did not start")
	}

	go func() {
		defer close(secondDone)
		coordination.RunLeader(secondCtx, secondDB, testLeaderLock, testLeaderFenceLock, func(ctx context.Context) {
			newStartOnce.Do(func() { close(newStarted) })
			<-ctx.Done()
		})
	}()
	oldPID := waitForAdvisoryLockPID(t, env.DB, testLeaderLock, 0)
	if err := env.DB.Exec("SELECT pg_terminate_backend(?)", oldPID).Error; err != nil {
		t.Fatalf("terminate first leader connection: %v", err)
	}

	select {
	case <-oldCanceled:
	case <-time.After(7 * time.Second):
		t.Fatal("former leader callback was not canceled after connection loss")
	}
	newPID := waitForAdvisoryLockPID(t, env.DB, testLeaderLock, oldPID)
	if newPID == oldPID {
		t.Fatal("standby did not acquire leadership after the old session ended")
	}
	select {
	case <-newStarted:
		t.Fatal("replacement leader overlapped the former callback")
	case <-time.After(200 * time.Millisecond):
	}

	releaseOld()
	select {
	case <-newStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("replacement leader did not start after the former callback stopped")
	}
}

func openLeaderTestPool(t *testing.T, cfg *config.Config) *gorm.DB {
	t.Helper()
	db, err := database.OpenWithPool(
		context.Background(),
		cfg.DatabaseURL,
		2,
		2,
		cfg.DBConnMaxLifetime,
		cfg.DBConnMaxIdleTime,
	)
	if err != nil {
		t.Fatalf("open leader test pool: %v", err)
	}
	return db
}

func closeLeaderTestPool(t *testing.T, db *gorm.DB) {
	t.Helper()
	sqlDB, err := db.DB()
	if err != nil {
		t.Errorf("open leader SQL pool for close: %v", err)
		return
	}
	if err := sqlDB.Close(); err != nil {
		t.Errorf("close leader test pool: %v", err)
	}
}

func waitForAdvisoryLockPID(t *testing.T, db *gorm.DB, lockID int64, excludedPID int64) int64 {
	t.Helper()
	deadline := time.Now().Add(7 * time.Second)
	for time.Now().Before(deadline) {
		var pid int64
		err := db.Raw(`SELECT pid
			FROM pg_locks
			WHERE locktype = 'advisory'
			  AND granted
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
			  AND classid = (((?::bigint >> 32) & 4294967295)::oid)
			  AND objid = ((?::bigint & 4294967295)::oid)
			  AND objsubid = 1
			  AND pid <> ?
			LIMIT 1`, lockID, lockID, excludedPID).Scan(&pid).Error
		if err != nil {
			t.Fatalf("inspect leader advisory lock: %v", err)
		}
		if pid != 0 {
			return pid
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for leader advisory lock")
	return 0
}

func waitForLeaderLoop(t *testing.T, done <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Errorf("%s leader loop did not stop", name)
	}
}
