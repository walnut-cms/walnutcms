package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/migrations"
	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

// receiptDriver keeps golang-migrate's cursor and locking, but executes each
// transactional up migration together with its durable completion receipt.
// The first baseline predates this ledger and is reconciled after the ledger
// tables have been created by an Atlas-generated migration.
type receiptDriver struct {
	postgres *postgres.Postgres
	pool     *sql.DB
	conn     *sql.Conn
	catalog  map[int64]MigrationDefinition
	current  MigrationDefinition
	attempt  uuid.UUID
	version  string
}

func newReceiptDriver(databaseURL, version string, definitions []MigrationDefinition) (*receiptDriver, error) {
	pool, err := sql.Open("postgres", databaseURL)
	if err != nil {
		return nil, err
	}
	conn, err := pool.Conn(context.Background())
	if err != nil {
		_ = pool.Close()
		return nil, err
	}
	p, err := postgres.WithConnection(context.Background(), conn, &postgres.Config{})
	if err != nil {
		_ = conn.Close()
		_ = pool.Close()
		return nil, err
	}
	catalog := make(map[int64]MigrationDefinition, len(definitions))
	for _, definition := range definitions {
		catalog[definition.ID] = definition
	}
	return &receiptDriver{postgres: p, pool: pool, conn: conn, catalog: catalog, version: version}, nil
}

func (*receiptDriver) Open(string) (database.Driver, error) {
	return nil, errors.New("receipt driver must use an existing connection")
}

func (d *receiptDriver) Close() error                { return errors.Join(d.postgres.Close(), d.pool.Close()) }
func (d *receiptDriver) Lock() error                 { return d.postgres.Lock() }
func (d *receiptDriver) Unlock() error               { return d.postgres.Unlock() }
func (d *receiptDriver) Version() (int, bool, error) { return d.postgres.Version() }
func (*receiptDriver) Drop() error                   { return errors.New("production migrations cannot drop a database") }

func (d *receiptDriver) SetVersion(version int, dirty bool) error {
	definition, exists := d.catalog[int64(version)]
	if !exists {
		return fmt.Errorf("migration %d is absent from the embedded catalog", version)
	}
	if dirty {
		d.current = definition
		d.attempt = uuid.Nil
		present, err := d.tableExists("migration_attempts")
		if err != nil {
			return err
		}
		if present {
			d.attempt = uuid.New()
			_, err = d.conn.ExecContext(context.Background(), `INSERT INTO migration_attempts
				(id, migration_id, sha256, status, runner_release, operation_id, started_at)
				VALUES ($1, $2, $3, 'running', $4, $5, now())`,
				d.attempt, definition.ID, definition.SHA256, d.version, os.Getenv("WALNUTCMS_OPERATION_ID"))
			if err != nil {
				return fmt.Errorf("record migration attempt %d: %w", definition.ID, err)
			}
		}
		if err := d.postgres.SetVersion(version, true); err != nil {
			d.failAttempt(err)
			return err
		}
		return nil
	}
	if d.current.ID != definition.ID {
		return fmt.Errorf("migration %d was not run by this coordinator", version)
	}
	if err := d.postgres.SetVersion(version, false); err != nil {
		return err
	}
	d.current = MigrationDefinition{}
	d.attempt = uuid.Nil
	return nil
}

func (d *receiptDriver) Run(body io.Reader) error {
	if d.current.ID == 0 {
		return errors.New("migration body has no selected catalog entry")
	}
	sqlBody, err := io.ReadAll(body)
	if err != nil {
		d.failAttempt(err)
		return err
	}
	digest := sha256.Sum256(sqlBody)
	if hex.EncodeToString(digest[:]) != d.current.SHA256 {
		err = fmt.Errorf("migration %d checksum differs from the embedded catalog", d.current.ID)
		d.failAttempt(err)
		return err
	}
	if err = validateMigrationTransactionSQL(sqlBody); err != nil {
		d.failAttempt(err)
		return err
	}
	if procedure, ok := nonTransactionalProcedures[d.current.ID]; ok {
		err := d.runNonTransactional(context.Background(), sqlBody, procedure)
		if err != nil {
			d.failAttempt(err)
			_, _ = d.conn.ExecContext(context.Background(), "UPDATE migration_attempts SET status='needs_repair' WHERE id=$1", d.attempt)
		}
		return err
	}
	if strings.Contains(strings.ToUpper(string(sqlBody)), "CONCURRENTLY") {
		err = fmt.Errorf("migration %d requires a declared nontransactional procedure", d.current.ID)
		d.failAttempt(err)
		return err
	}
	ctx := context.Background()
	tx, err := d.conn.BeginTx(ctx, nil)
	if err != nil {
		d.failAttempt(err)
		return err
	}
	rollback := func(cause error) error {
		_ = tx.Rollback()
		d.failAttempt(cause)
		return cause
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL synchronous_commit = on"); err != nil {
		return rollback(err)
	}
	if _, err = tx.ExecContext(ctx, "SET LOCAL standard_conforming_strings = on"); err != nil {
		return rollback(err)
	}
	if _, err = tx.ExecContext(ctx, string(sqlBody)); err != nil {
		return rollback(err)
	}
	var ledgerPresent bool
	if err = tx.QueryRowContext(ctx, "SELECT to_regclass('public.migration_receipts') IS NOT NULL").Scan(&ledgerPresent); err != nil {
		return rollback(err)
	}
	if ledgerPresent {
		if _, err = tx.ExecContext(ctx, `INSERT INTO schema_compatibility_states (id, schema_contract)
			VALUES ('global', 1) ON CONFLICT (id) DO NOTHING`); err != nil {
			return rollback(err)
		}
		if _, err = tx.ExecContext(ctx, `UPDATE schema_compatibility_states
			SET generation = generation + 1, updated_at = now() WHERE id = 'global'`); err != nil {
			return rollback(err)
		}
		// The first migration predates the ledger. Its execution was already
		// established by golang-migrate before this migration could run.
		if len(d.catalog) > 1 {
			var first MigrationDefinition
			for _, candidate := range d.catalog {
				if first.ID == 0 || candidate.ID < first.ID {
					first = candidate
				}
			}
			if first.ID < d.current.ID {
				if _, err = tx.ExecContext(ctx, `INSERT INTO migration_receipts
					(migration_id, sha256, runner_release, operation_id, schema_contract, applied_at)
					VALUES ($1, $2, 'imported_pre_ledger', '', 1, now())
					ON CONFLICT (migration_id) DO NOTHING`, first.ID, first.SHA256); err != nil {
					return rollback(err)
				}
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO migration_receipts
			(migration_id, sha256, runner_release, operation_id, schema_contract, applied_at)
			SELECT $1, $2, $3, $4, schema_contract, now()
			FROM schema_compatibility_states WHERE id = 'global'`,
			d.current.ID, d.current.SHA256, d.version, os.Getenv("WALNUTCMS_OPERATION_ID")); err != nil {
			return rollback(err)
		}
		if err = raiseRollbackFloor(ctx, tx, d.current.ID); err != nil {
			return rollback(err)
		}
		if d.attempt != uuid.Nil {
			if _, err = tx.ExecContext(ctx, `UPDATE migration_attempts
				SET status = 'applied', completed_at = now() WHERE id = $1`, d.attempt); err != nil {
				return rollback(err)
			}
		}
	}
	if err = tx.Commit(); err != nil {
		d.failAttempt(err)
		return err
	}
	return nil
}

// raiseRollbackFloor records, in the migration's own transaction, that only
// releases containing this migration may run once it is applied.
func raiseRollbackFloor(ctx context.Context, tx *sql.Tx, migrationID int64) error {
	if !migrations.BreaksOlderReleasesAt(migrationID) {
		return nil
	}
	result, err := tx.ExecContext(ctx, `UPDATE schema_compatibility_states
		SET rollback_floor_migration = GREATEST(rollback_floor_migration, $1) WHERE id = 'global'`, migrationID)
	if err != nil {
		return fmt.Errorf("record rollback floor for migration %d: %w", migrationID, err)
	}
	if rows, err := result.RowsAffected(); err != nil || rows != 1 {
		return fmt.Errorf("record rollback floor for migration %d: compatibility state is missing", migrationID)
	}
	return nil
}

func (d *receiptDriver) tableExists(name string) (bool, error) {
	var exists bool
	err := d.conn.QueryRowContext(context.Background(), "SELECT to_regclass($1) IS NOT NULL", "public."+name).Scan(&exists)
	return exists, err
}

func (d *receiptDriver) failAttempt(cause error) {
	if d.attempt == uuid.Nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = d.conn.ExecContext(ctx, `UPDATE migration_attempts
		SET status = 'failed', error_message = $2, completed_at = now() WHERE id = $1`,
		d.attempt, cause.Error())
}

func verifyMigrationReceipts(d *receiptDriver, catalog []MigrationDefinition, current int) error {
	ledgerPresent, err := d.tableExists("migration_receipts")
	if err != nil {
		return err
	}
	if !ledgerPresent {
		if len(catalog) > 1 && current >= int(catalog[1].ID) {
			return fmt.Errorf("migration receipts are missing at database version %d", current)
		}
		return nil
	}
	rows, err := d.conn.QueryContext(context.Background(), "SELECT migration_id, sha256 FROM migration_receipts ORDER BY migration_id")
	if err != nil {
		return err
	}
	defer rows.Close()
	recorded := make(map[int64]string)
	for rows.Next() {
		var id int64
		var checksum string
		if err := rows.Scan(&id, &checksum); err != nil {
			return err
		}
		recorded[id] = strings.TrimSpace(checksum)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, definition := range catalog {
		if definition.ID > int64(current) {
			if _, exists := recorded[definition.ID]; exists {
				return fmt.Errorf("migration %d has a receipt beyond the database cursor", definition.ID)
			}
			continue
		}
		checksum, exists := recorded[definition.ID]
		if !exists {
			return fmt.Errorf("migration %d has no completion receipt", definition.ID)
		}
		if checksum != definition.SHA256 {
			return fmt.Errorf("migration %d checksum differs from its completion receipt", definition.ID)
		}
		delete(recorded, definition.ID)
	}
	if len(recorded) != 0 {
		return errors.New("database contains migration receipts unknown to this release")
	}
	var unresolved bool
	if err := d.conn.QueryRowContext(context.Background(), `SELECT EXISTS (
		SELECT 1 FROM migration_attempts WHERE status IN ('running', 'needs_repair'))`).Scan(&unresolved); err != nil {
		return err
	}
	if unresolved {
		return errors.New("a migration attempt needs reconciliation before new work can begin")
	}
	return nil
}
