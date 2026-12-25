package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/coordination"
	"github.com/walnut-cms/walnutcms/internal/database"
)

// HoldUpdateMaintenance drains every serving process and keeps writes fenced
// until release is called. The update agent uses this before taking its
// recovery dump and retains the barrier through the schema migration.
func HoldUpdateMaintenance(ctx context.Context, databaseURL string) (func(), error) {
	if databaseURL == "" {
		return nil, fmt.Errorf("database configuration unavailable")
	}
	coordinationDB, err := database.OpenWithPool(ctx, databaseURL, 4, 4, 30*time.Minute, 5*time.Minute)
	if err != nil {
		return nil, fmt.Errorf("open update coordination database: %w", err)
	}
	sqlDB, err := coordinationDB.DB()
	if err != nil {
		return nil, fmt.Errorf("open update coordination pool: %w", err)
	}

	maintenanceCtx, releaseMaintenance, err := HoldMaintenanceLease(ctx, coordinationDB, "system-update", "system update in progress")
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("start update maintenance: %w", err)
	}
	releaseTraffic, err := HoldRestoreTrafficBarrier(maintenanceCtx, coordinationDB)
	if err != nil {
		releaseMaintenance()
		_ = sqlDB.Close()
		return nil, fmt.Errorf("wait for process work drain: %w", err)
	}

	var releaseOnce sync.Once
	return func() {
		releaseOnce.Do(func() {
			releaseTraffic()
			releaseMaintenance()
			_ = sqlDB.Close()
		})
	}, nil
}

// RunMigrationsWithMaintenance drains every serving process before applying a
// schema upgrade. Processes running an older binary remain drained after the
// lease is released because maintenance resume verifies schema compatibility.
// Running it by hand switches the installation to this release, even if the
// release controller selected another one before.
func RunMigrationsWithMaintenance(ctx context.Context, cfg *config.Config) error {
	if cfg == nil || cfg.DatabaseURL == "" {
		return fmt.Errorf("database configuration unavailable")
	}
	coordinationDB, err := database.OpenWithPool(
		ctx,
		cfg.DatabaseURL,
		4,
		4,
		cfg.DBConnMaxLifetime,
		cfg.DBConnMaxIdleTime,
	)
	if err != nil {
		return fmt.Errorf("open migration coordination database: %w", err)
	}
	sqlDB, err := coordinationDB.DB()
	if err != nil {
		return fmt.Errorf("open migration coordination pool: %w", err)
	}
	defer sqlDB.Close()

	maintenanceCtx, releaseMaintenance, err := HoldMaintenanceLease(ctx, coordinationDB, "schema-migration", "database migration in progress")
	if err != nil {
		return fmt.Errorf("start migration maintenance: %w", err)
	}
	defer releaseMaintenance()

	releaseWork, err := HoldRestoreTrafficBarrier(maintenanceCtx, coordinationDB)
	if err != nil {
		return fmt.Errorf("wait for process work drain: %w", err)
	}
	defer releaseWork()

	return coordination.WithAdvisoryLock(
		coordinationDB,
		coordination.StartupInitializationLock,
		func() error {
			if err := database.ReleaseControllerSelection(coordinationDB); err != nil {
				return fmt.Errorf("switch from the controller-selected release: %w", err)
			}
			return database.RunMigrationsLocked()
		},
	)
}
