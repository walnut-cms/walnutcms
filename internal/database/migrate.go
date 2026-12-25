package database

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"strings"
	"sync"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/releasecompat"
	"github.com/walnut-cms/walnutcms/migrations"
)

const migrationAdvisoryLock int64 = 0x57414c4e4d494752 // "WALNMIGR"

const schemaContract = 1

var runtimeRelease = struct {
	sync.RWMutex
	version    string
	commit     string
	generation int64
	validated  runtimeCompatibilityValidation
}{version: "dev", commit: "unknown"}

func SetRuntimeReleaseIdentity(version, commit string) {
	runtimeRelease.Lock()
	defer runtimeRelease.Unlock()
	runtimeRelease.version = version
	runtimeRelease.commit = commit
	runtimeRelease.generation = 0
	runtimeRelease.validated = runtimeCompatibilityValidation{}
}

// WithMigrationLock serializes schema-changing work across processes. The
// advisory lock is held on one dedicated GORM connection for the duration of
// work so callers can cover pg_restore and golang-migrate together.
func WithMigrationLock(work func() error) error {
	if work == nil {
		return fmt.Errorf("migration lock work is required")
	}
	db, _ := connectionSnapshot()
	if db == nil {
		return fmt.Errorf("database is not connected")
	}
	return db.Connection(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_lock(?)", migrationAdvisoryLock).Error; err != nil {
			return err
		}
		defer func() {
			_ = tx.Exec("SELECT pg_advisory_unlock(?)", migrationAdvisoryLock).Error
		}()
		return work()
	})
}

// RunMigrationsLocked serializes migration execution across processes. The
// advisory lock is held on one dedicated GORM connection while golang-migrate
// performs its work through its own connection pool.
func RunMigrationsLocked() error {
	_, databaseURL := connectionSnapshot()
	if databaseURL == "" {
		return fmt.Errorf("database is not connected")
	}
	return WithMigrationLock(func() error {
		return RunMigrations(databaseURL)
	})
}

func ExpectedMigrationVersion() (uint, error) {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return 0, err
	}
	return uint(catalog[len(catalog)-1].ID), nil
}

// CheckSchemaVersion checks that this build can run against the database as
// recorded by its migration ledger: every migration this build knows has been
// applied with the same checksum, no applied migration was reviewed as
// breaking older releases beyond this build's catalog, and every active data
// format is understood. A database ahead of this build is allowed, which is
// what makes rolling back to an older release possible.
func CheckSchemaVersion() (checkErr error) {
	db := GetDB()
	if db == nil {
		return fmt.Errorf("database is not connected")
	}
	ledger, state, err := LoadCompatibilityLedger(db)
	if err != nil {
		return err
	}
	runtimeRelease.RLock()
	version, commit := runtimeRelease.version, runtimeRelease.commit
	generation := runtimeRelease.generation
	runtimeRelease.RUnlock()
	// Controller selection fences builds even when they share a migration head.
	// An ordinary image/Helm rollback must not bypass the controller by selecting
	// another binary while the controller manages this installation.
	if state.ControllerOperationID != "" &&
		(state.ControllerReleaseVersion != version || state.ControllerBuildCommit != commit) {
		return fmt.Errorf("the release controller selected %s, not %s; to switch by hand, run 'walnutcms migrate --drain' with %s", state.ControllerReleaseVersion, version, version)
	}
	if state.ControllerOperationID != "" && generation != 0 && generation != state.Generation {
		return errors.New("process deployment generation is stale; restart through the release controller")
	}
	defer func() {
		runtimeRelease.Lock()
		defer runtimeRelease.Unlock()
		if checkErr == nil && state.ControllerOperationID != "" {
			if runtimeRelease.generation == 0 {
				runtimeRelease.generation = state.Generation
			} else if runtimeRelease.generation != state.Generation {
				checkErr = errors.New("concurrent generation change requires process restart")
			}
		}
		if checkErr == nil {
			runtimeRelease.validated = runtimeCompatibilityValidation{DB: db, Stamp: compatibilityStamp(state, uint(ledger.MigrationCursor))}
		} else {
			runtimeRelease.validated = runtimeCompatibilityValidation{}
		}
	}()
	if state.Generation < 1 {
		return errors.New("database compatibility generation is invalid")
	}
	self, err := ReleaseMetadata(version, commit)
	if err != nil {
		return err
	}
	if problems := self.Problems(ledger); len(problems) != 0 {
		return fmt.Errorf("database is not compatible with release %s: %s", version, strings.Join(problems, "; "))
	}
	return nil
}

// CheckTargetRelease evaluates another release, described by its verified
// compatibility metadata, against the database before the controller selects
// it. It uses the same rules as CheckSchemaVersion.
func CheckTargetRelease(db *gorm.DB, target releasecompat.Bundle) error {
	problems, err := TargetReleaseProblems(db, target)
	if err != nil {
		return err
	}
	if len(problems) != 0 {
		return fmt.Errorf("%s cannot run against this database: %s", target.SourceVersion, strings.Join(problems, "; "))
	}
	return nil
}

// TargetReleaseProblems lists every reason a release cannot run against the
// database, for display before a Super Admin chooses a rollback target.
func TargetReleaseProblems(db *gorm.DB, target releasecompat.Bundle) ([]string, error) {
	if db == nil || target.SourceVersion == "" || target.MigrationHead <= 0 {
		return nil, errors.New("target release metadata and database are required")
	}
	ledger, state, err := LoadCompatibilityLedger(db)
	if err != nil {
		return nil, err
	}
	if state.Generation < 1 {
		return nil, errors.New("database compatibility generation is invalid")
	}
	return target.Problems(ledger), nil
}

// LoadCompatibilityLedger reads the recorded database state that decides
// which releases may run against it.
func LoadCompatibilityLedger(db *gorm.DB) (releasecompat.Ledger, models.SchemaCompatibilityState, error) {
	var ledger releasecompat.Ledger
	var state models.SchemaCompatibilityState
	var cursor struct {
		Version int64
		Dirty   bool
	}
	if err := db.Raw("SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&cursor).Error; err != nil {
		return ledger, state, fmt.Errorf("read schema version: %w", err)
	}
	if err := db.Where("id = 'global'").First(&state).Error; err != nil {
		return ledger, state, fmt.Errorf("read schema compatibility state: %w", err)
	}
	var receipts []models.MigrationReceipt
	if err := db.Order("migration_id ASC").Find(&receipts).Error; err != nil {
		return ledger, state, fmt.Errorf("read migration receipts: %w", err)
	}
	var unresolved bool
	if err := db.Raw(`SELECT EXISTS (SELECT 1 FROM migration_attempts WHERE status IN ('running', 'needs_repair'))
		OR EXISTS (SELECT 1 FROM data_migration_progress WHERE status <> 'applied')`).Scan(&unresolved).Error; err != nil {
		return ledger, state, fmt.Errorf("read migration attempts: %w", err)
	}
	var applied []string
	if err := db.Model(&models.DataMigrationProgress{}).Where("status = 'applied'").Order("id").Pluck("id", &applied).Error; err != nil {
		return ledger, state, fmt.Errorf("read data migrations: %w", err)
	}
	ledger = releasecompat.Ledger{
		MigrationCursor: cursor.Version, Dirty: cursor.Dirty, UnresolvedWork: unresolved,
		Receipts: make([]releasecompat.Migration, 0, len(receipts)), RollbackFloor: state.RollbackFloorMigration,
		SchemaContract: state.SchemaContract, ActiveDataCapabilities: state.ActiveDataCapabilities,
		RequiredReaderCapabilities: state.RequiredReaderCapabilities, RequiredWriterCapabilities: state.RequiredWriterCapabilities,
		ActiveFeatures: state.ActiveFeatures, AppliedDataMigrations: applied,
	}
	for _, receipt := range receipts {
		ledger.Receipts = append(ledger.Receipts, releasecompat.Migration{ID: receipt.MigrationID, SHA256: strings.TrimSpace(receipt.SHA256)})
	}
	return ledger, state, nil
}

// ReleaseMetadata describes this build: its embedded migrations and their
// compatibility reviews, registered data transformations, and compiled data
// capabilities. Release publication writes it as the compatibility artifact.
func ReleaseMetadata(version, commit string) (releasecompat.Bundle, error) {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return releasecompat.Bundle{}, err
	}
	bundle := releasecompat.Bundle{
		SchemaVersion: releasecompat.BundleSchema, SourceVersion: version, SourceBuildCommit: commit,
		SchemaContract: schemaContract, MigrationHead: catalog[len(catalog)-1].ID,
		Migrations:               make([]releasecompat.Migration, 0, len(catalog)),
		ReadableDataCapabilities: append([]string{}, releasecompat.ReadableDataCapabilities...),
		WritableDataCapabilities: append([]string{}, releasecompat.WritableDataCapabilities...),
		AllowedFeatures:          append([]string{}, releasecompat.AllowedFeatures...),
		FeatureActivations:       append([]releasecompat.FeatureActivation{}, releasecompat.FeatureActivations...),
	}
	for _, definition := range catalog {
		bundle.Migrations = append(bundle.Migrations, releasecompat.Migration{
			ID: definition.ID, SHA256: definition.SHA256, BreaksOlderReleases: migrations.BreaksOlderReleasesAt(definition.ID),
		})
	}
	jobs, err := orderedReleaseDataMigrations(catalog)
	if err != nil {
		return releasecompat.Bundle{}, err
	}
	for _, job := range jobs {
		bundle.DataMigrations = append(bundle.DataMigrations, releasecompat.DataMigration{ID: job.ID, RequiredSchema: job.RequiredSchema})
	}
	return bundle, nil
}

func RunMigrations(databaseURL string) error {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return err
	}
	sourceDriver, err := iofs.New(migrationSource, ".")
	if err != nil {
		return err
	}
	runtimeRelease.RLock()
	runnerVersion := runtimeRelease.version
	runtimeRelease.RUnlock()
	driver, err := newReceiptDriver(databaseURL, runnerVersion, catalog)
	if err != nil {
		return err
	}
	m, err := migrate.NewWithInstance(
		"iofs",
		sourceDriver,
		"postgres-with-receipts",
		driver,
	)
	if err != nil {
		_ = driver.Close()
		return err
	}
	defer m.Close()
	current, dirty, err := driver.Version()
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("database migration %d is dirty; inspect its receipt before repairing the cursor", current)
	}
	if current > int(catalog[len(catalog)-1].ID) {
		// Helm and Compose can invoke a target image's migration command while
		// moving the application backward. Never run an older catalog; apply the
		// same compatibility rules as application startup.
		return CheckSchemaVersion()
	}
	if err := verifyMigrationReceipts(driver, catalog, current); err != nil {
		return err
	}
	jobs, err := newDataMigrationRunner(databaseURL, catalog)
	if err != nil {
		return err
	}
	defer jobs.Close()
	// Data transformations run right after the schema migration they need and
	// before any later one, so a skipped-version upgrade applies each release's
	// expand, backfill, and contract steps in their published order.
	if err := jobs.RunThrough(context.Background(), int64(current)); err != nil {
		return err
	}
	for _, definition := range catalog {
		if definition.ID <= int64(current) {
			continue
		}
		if err := m.Migrate(uint(definition.ID)); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			return err
		}
		applied, dirty, err := driver.Version()
		if err != nil {
			return err
		}
		if dirty || int64(applied) != definition.ID {
			return fmt.Errorf("database migration %d did not complete cleanly", definition.ID)
		}
		if err := verifyMigrationReceipts(driver, catalog, applied); err != nil {
			return err
		}
		if err := jobs.RunThrough(context.Background(), definition.ID); err != nil {
			return err
		}
	}
	slog.Info("Migrations completed successfully")
	return nil
}

// RepairCommittedMigrationCursor clears a dirty golang-migrate cursor only
// when a transactionally committed receipt proves that exact migration ran.
// It is deliberately separate from normal migration execution.
func RepairCommittedMigrationCursor(databaseURL string) error {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return err
	}
	driver, err := newReceiptDriver(databaseURL, "cursor-repair", catalog)
	if err != nil {
		return err
	}
	defer driver.Close()
	if err := driver.Lock(); err != nil {
		return err
	}
	defer driver.Unlock()
	current, dirty, err := driver.Version()
	if err != nil {
		return err
	}
	if !dirty {
		return fmt.Errorf("database migration cursor is not dirty")
	}
	definition, known := driver.catalog[int64(current)]
	if !known {
		return fmt.Errorf("dirty migration %d is unknown to this binary", current)
	}
	var checksum string
	err = driver.conn.QueryRowContext(context.Background(),
		"SELECT sha256 FROM migration_receipts WHERE migration_id = $1", current).Scan(&checksum)
	if err != nil || strings.TrimSpace(checksum) != definition.SHA256 {
		return fmt.Errorf("dirty migration %d has no matching committed receipt; repair requires inspection", current)
	}
	if procedure, ok := nonTransactionalProcedures[int64(current)]; ok {
		valid, err := procedure.Inspect(context.Background(), driver.conn)
		if err != nil || !valid {
			return errors.New("nontransactional migration postconditions require repair")
		}
	}
	if err := driver.reconcileCommittedAttempts(definition); err != nil {
		return err
	}
	if err := verifyMigrationReceipts(driver, catalog, current); err != nil {
		return err
	}
	return driver.postgres.SetVersion(current, false)
}

// RepairUnstartedMigrationAttempts handles a crash after an attempt was
// recorded but before golang-migrate marked its cursor dirty. Transactional
// DDL cannot have committed without the corresponding receipt.
func RepairUnstartedMigrationAttempts(databaseURL string) error {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return err
	}
	driver, err := newReceiptDriver(databaseURL, "attempt-repair", catalog)
	if err != nil {
		return err
	}
	defer driver.Close()
	if err := driver.Lock(); err != nil {
		return err
	}
	defer driver.Unlock()
	current, dirty, err := driver.Version()
	if err != nil {
		return err
	}
	if dirty {
		return fmt.Errorf("migration cursor %d is dirty; inspect the receipt first", current)
	}
	rows, err := driver.conn.QueryContext(context.Background(), `SELECT a.migration_id, a.sha256,
		EXISTS (SELECT 1 FROM migration_receipts r WHERE r.migration_id = a.migration_id)
		FROM migration_attempts a WHERE a.status = 'running'`)
	if err != nil {
		return err
	}
	var attemptCount int
	for rows.Next() {
		var id int64
		var checksum string
		var hasReceipt bool
		if err := rows.Scan(&id, &checksum, &hasReceipt); err != nil {
			_ = rows.Close()
			return err
		}
		definition, known := driver.catalog[id]
		if !known || strings.TrimSpace(checksum) != definition.SHA256 || id <= int64(current) || hasReceipt {
			_ = rows.Close()
			return fmt.Errorf("migration attempt %d cannot be proven unstarted", id)
		}
		attemptCount++
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if attemptCount == 0 {
		return errors.New("there are no safely reconcilable migration attempts")
	}
	result, err := driver.conn.ExecContext(context.Background(), `UPDATE migration_attempts
		SET status = 'failed', error_message = 'interrupted before migration execution', completed_at = now()
		WHERE status = 'running' AND migration_id > $1`, current)
	if err != nil {
		return err
	}
	updatedCount, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updatedCount != int64(attemptCount) {
		return errors.New("migration attempt count changed during reconciliation")
	}
	return verifyMigrationReceipts(driver, catalog, current)
}

// RepairRolledBackMigration rewinds bookkeeping to the committed predecessor
// only for this driver's transactional migrations. It executes no down SQL.
// Absence of the atomic receipt proves no transaction committed; the complete
// predecessor ledger and immutable attempt checksum must also agree.
func RepairRolledBackMigration(databaseURL string) error {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return err
	}
	driver, err := newReceiptDriver(databaseURL, "transaction-repair", catalog)
	if err != nil {
		return err
	}
	defer driver.Close()
	if err := driver.Lock(); err != nil {
		return err
	}
	defer driver.Unlock()
	current, dirty, err := driver.Version()
	if err != nil {
		return err
	}
	if !dirty {
		return errors.New("cursor is clean")
	}
	index := -1
	for i, item := range catalog {
		if item.ID == int64(current) {
			index = i
		}
	}
	if index <= 1 {
		return errors.New("baseline/ledger bootstrap failure needs explicit recovery")
	}
	definition := catalog[index]
	if _, ok := nonTransactionalProcedures[definition.ID]; ok {
		return errors.New("use the declared nontransactional repair")
	}
	body, err := fs.ReadFile(migrationSource, definition.Name)
	if err != nil {
		return err
	}
	if strings.Contains(strings.ToUpper(string(body)), "CONCURRENTLY") {
		return errors.New("nontransactional SQL cannot use transactional receipt repair")
	}
	if err := validateMigrationTransactionSQL(body); err != nil {
		return err
	}
	var receiptCount int64
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM migration_receipts WHERE migration_id >= $1", current).Scan(&receiptCount); err != nil {
		return err
	}
	if receiptCount != 0 {
		return errors.New("migration has a committed receipt; use receipt repair")
	}
	var attempts int64
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT count(*) FROM migration_attempts WHERE migration_id=$1 AND sha256=$2 AND status IN ('running','failed')", current, definition.SHA256).Scan(&attempts); err != nil {
		return err
	}
	if attempts == 0 {
		return errors.New("no immutable transactional attempt proves this failure")
	}
	var conflicting bool
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT EXISTS (SELECT 1 FROM migration_attempts WHERE migration_id=$1 AND sha256<>$2)", current, definition.SHA256).Scan(&conflicting); err != nil {
		return err
	}
	if conflicting {
		return errors.New("transaction attempt checksum differs from the immutable migration")
	}
	previous := int(catalog[index-1].ID)
	// Close interrupted attempts as failed first; their original diagnostics stay.
	if _, err := driver.conn.ExecContext(context.Background(), `UPDATE migration_attempts SET status='failed',completed_at=now(),error_message=error_message || '; audited uncommitted transaction repair' WHERE migration_id=$1 AND sha256=$2 AND status IN ('running','failed')`, current, definition.SHA256); err != nil {
		return err
	}
	if err := verifyMigrationReceipts(driver, catalog, previous); err != nil {
		return err
	}
	return driver.postgres.SetVersion(previous, false)
}
