package coordination

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

const (
	WorkerLeaderLock          int64 = 0x57414c4e574f524b // "WALNWORK"
	WorkerLeaderFenceLock     int64 = 0x57414c4e46454e43 // "WALNFENC"
	StartupInitializationLock int64 = 0x57414c4e494e4954 // "WALNINIT"
	PluginPackageInstallLock  int64 = 0x57414c4e504c5547 // "WALNPLUG"
	// BackupRepositoryLock is held exclusively by whatever is working with a
	// backup repository. Removing stored files takes it shared, so no file a
	// running backup or restore relies on disappears halfway through.
	BackupRepositoryLock int64 = 0x57414c4e46494c45 // "WALNFILE"
)

// WithAdvisoryLock serializes a finite database-backed operation on a pinned
// PostgreSQL connection. The session lock is released even when work fails;
// PostgreSQL also releases it automatically if the process or connection dies.
func WithAdvisoryLock(db *gorm.DB, lockID int64, work func() error) error {
	if db == nil {
		return fmt.Errorf("coordination database is unavailable")
	}
	if work == nil {
		return fmt.Errorf("coordinated work is required")
	}
	return db.Connection(func(conn *gorm.DB) (err error) {
		if err := conn.Exec("SELECT pg_advisory_lock(?)", lockID).Error; err != nil {
			return err
		}
		defer func() {
			unlockErr := conn.Exec("SELECT pg_advisory_unlock(?)", lockID).Error
			err = errors.Join(err, unlockErr)
		}()
		return work()
	})
}

// RunLeader repeatedly attempts to own a PostgreSQL advisory lock. Its pool
// must provide two dedicated connections: one owns leadership and the other
// fences callback work. If leadership is lost, the surviving fence remains
// held until the old callback has stopped, so a replacement cannot overlap it.
func RunLeader(ctx context.Context, db *gorm.DB, lockID, fenceLockID int64, work func(context.Context)) {
	for ctx.Err() == nil {
		acquired := false
		err := db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
			if err := conn.Raw("SELECT pg_try_advisory_lock(?)", lockID).Scan(&acquired).Error; err != nil {
				return err
			}
			if !acquired {
				return nil
			}
			defer func() { _ = conn.Exec("SELECT pg_advisory_unlock(?)", lockID).Error }()

			return db.WithContext(ctx).Connection(func(fence *gorm.DB) error {
				if err := fence.Exec("SELECT pg_advisory_lock(?)", fenceLockID).Error; err != nil {
					return err
				}
				defer func() { _ = fence.Exec("SELECT pg_advisory_unlock(?)", fenceLockID).Error }()

				// The leader connection may have failed while this process waited for
				// the former leader's fence. Verify ownership before starting work.
				if err := checkConnection(conn); err != nil {
					return err
				}

				leaderCtx, cancel := context.WithCancel(ctx)
				done := make(chan struct{})
				go func() {
					defer close(done)
					work(leaderCtx)
				}()

				ticker := time.NewTicker(5 * time.Second)
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						cancel()
						<-done
						return nil
					case <-done:
						cancel()
						return nil
					case <-ticker.C:
						leaderErr := checkConnection(conn)
						fenceErr := checkConnection(fence)
						if leaderErr != nil || fenceErr != nil {
							cancel()
							<-done
							return errors.Join(leaderErr, fenceErr)
						}
					}
				}
			})
		})
		if err != nil && ctx.Err() == nil {
			slog.Error("Worker leadership connection error", "error", err)
		}
		if ctx.Err() != nil {
			return
		}
		if !acquired {
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
		}
	}
}

func checkConnection(conn *gorm.DB) error {
	var healthy int
	if err := conn.Raw("SELECT 1").Scan(&healthy).Error; err != nil {
		return err
	}
	if healthy != 1 {
		return gorm.ErrInvalidDB
	}
	return nil
}
