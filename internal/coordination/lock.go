package coordination

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"gorm.io/gorm"
)

const heldLockCheckInterval = 5 * time.Second

var ErrLockHeld = errors.New("advisory lock is held by another session")

// TryHoldAdvisoryLock takes an exclusive session lock and keeps it until the
// returned function is called. It returns ErrLockHeld once the lock has stayed
// taken for wait. PostgreSQL drops the lock when its connection dies, so the
// returned context is canceled if that happens.
func TryHoldAdvisoryLock(ctx context.Context, db *gorm.DB, lockID int64, wait time.Duration) (context.Context, func(), error) {
	if db == nil {
		return nil, nil, fmt.Errorf("coordination database is unavailable")
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, nil, err
	}
	conn, err := sqlDB.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		var acquired bool
		if err := conn.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", lockID).Scan(&acquired); err != nil {
			_ = conn.Close()
			return nil, nil, err
		}
		if acquired {
			break
		}
		if !time.Now().Before(deadline) {
			_ = conn.Close()
			return nil, nil, ErrLockHeld
		}
		select {
		case <-ctx.Done():
			_ = conn.Close()
			return nil, nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}

	heldCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(heldLockCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-heldCtx.Done():
				return
			case <-ticker.C:
				if err := conn.PingContext(heldCtx); err != nil && heldCtx.Err() == nil {
					slog.Error("Lost the connection holding an advisory lock", "lock", lockID, "error", err)
					cancel()
					return
				}
			}
		}
	}()
	return heldCtx, func() {
		cancel()
		<-done
		unlockCtx, unlockCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer unlockCancel()
		_, _ = conn.ExecContext(unlockCtx, "SELECT pg_advisory_unlock($1)", lockID)
		_ = conn.Close()
	}, nil
}

// WhileStoredFilesRemovable runs a short removal of local media or plugin
// packages, unless a backup or restore still needs the files. It then returns
// ErrLockHeld without running remove, and the caller tries again later. The
// lock takes one connection, so remove must not use the database.
func WhileStoredFilesRemovable(ctx context.Context, db *gorm.DB, remove func() error) error {
	if db == nil {
		return fmt.Errorf("coordination database is unavailable")
	}
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var acquired bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock_shared(?)", BackupRepositoryLock).Scan(&acquired).Error; err != nil {
			return err
		}
		if !acquired {
			return ErrLockHeld
		}
		return remove()
	})
}
