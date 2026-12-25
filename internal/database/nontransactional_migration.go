package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"io/fs"
	"os"
	"strings"
	"time"
)

// A nontransactional procedure is compiled release code, bound to the exact
// Atlas SQL checksum. Inspect must verify physical validity (for indexes,
// pg_index.indisvalid), not merely existence. Resume repairs a declared partial
// state and converges to the intended schema without dropping user data.
type NonTransactionalProcedure struct {
	MigrationID int64
	SHA256      string
	Inspect     func(context.Context, *sql.Conn) (bool, error)
	Resume      func(context.Context, *sql.Conn, []byte) error
}

var nonTransactionalProcedures = map[int64]NonTransactionalProcedure{}

func RegisterNonTransactionalProcedure(p NonTransactionalProcedure) {
	if p.MigrationID <= 0 || len(p.SHA256) != 64 || p.Inspect == nil || p.Resume == nil {
		panic("invalid nontransactional migration procedure")
	}
	if _, exists := nonTransactionalProcedures[p.MigrationID]; exists {
		panic("duplicate nontransactional migration procedure")
	}
	nonTransactionalProcedures[p.MigrationID] = p
}

func (d *receiptDriver) runNonTransactional(ctx context.Context, body []byte, p NonTransactionalProcedure) error {
	if p.SHA256 != d.current.SHA256 {
		return errors.New("nontransactional procedure checksum differs from immutable migration")
	}
	complete, err := p.Inspect(ctx, d.conn)
	if err != nil {
		return err
	}
	if !complete {
		if err := p.Resume(ctx, d.conn, body); err != nil {
			return err
		}
		complete, err = p.Inspect(ctx, d.conn)
		if err != nil {
			return err
		}
		if !complete {
			return errors.New("nontransactional postconditions remain unproven")
		}
	}
	// Physical completion and this receipt cannot commit atomically. A crash
	// before this transaction is repaired only by rerunning Inspect and Resume.
	tx, err := d.conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SET LOCAL synchronous_commit = on"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO migration_receipts (migration_id,sha256,runner_release,operation_id,schema_contract,applied_at)
 SELECT $1,$2,$3,$4,schema_contract,now() FROM schema_compatibility_states WHERE id='global'`, d.current.ID, d.current.SHA256, d.version, os.Getenv("WALNUTCMS_OPERATION_ID")); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schema_compatibility_states SET generation=generation+1,updated_at=now() WHERE id='global'`); err != nil {
		return err
	}
	if err := raiseRollbackFloor(ctx, tx, d.current.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE migration_attempts SET status='applied',completed_at=now() WHERE id=$1`, d.attempt); err != nil {
		return err
	}
	return tx.Commit()
}

// RepairNonTransactionalMigration is an operator-only repair under the normal
// migration lock. Callers must retain the durable maintenance fence. Unknown
// partial states are rejected by the compiled procedure, never cleared blindly.
func RepairNonTransactionalMigration(databaseURL string) error {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		return err
	}
	driver, err := newReceiptDriver(databaseURL, "nontransactional-repair", catalog)
	if err != nil {
		return err
	}
	defer driver.Close()
	if err := driver.Lock(); err != nil {
		return err
	}
	defer driver.Unlock()
	head, dirty, err := driver.Version()
	if err != nil {
		return err
	}
	if !dirty {
		return errors.New("cursor is clean; no nontransactional repair is required")
	}
	definition, ok := driver.catalog[int64(head)]
	if !ok {
		return errors.New("dirty migration is unknown to this release")
	}
	procedure, ok := nonTransactionalProcedures[int64(head)]
	if !ok || procedure.SHA256 != definition.SHA256 {
		return errors.New("no matching declared repair procedure")
	}
	var receipt string
	if err := driver.conn.QueryRowContext(context.Background(), "SELECT sha256 FROM migration_receipts WHERE migration_id=$1", head).Scan(&receipt); err == nil {
		if strings.TrimSpace(receipt) != definition.SHA256 {
			return errors.New("receipt checksum mismatch")
		}
		valid, err := procedure.Inspect(context.Background(), driver.conn)
		if err != nil {
			return err
		}
		if !valid {
			return errors.New("committed migration postconditions changed")
		}
		if err := driver.reconcileCommittedAttempts(definition); err != nil {
			return err
		}
		if err := verifyMigrationReceipts(driver, catalog, head); err != nil {
			return err
		}
		return driver.postgres.SetVersion(head, false)
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	body, err := fs.ReadFile(migrationSource, definition.Name)
	if err != nil {
		return err
	}
	driver.current = definition
	driver.attempt = uuid.New()
	if _, err := driver.conn.ExecContext(context.Background(), `INSERT INTO migration_attempts (id,migration_id,sha256,status,runner_release,operation_id,started_at) VALUES ($1,$2,$3,'running','nontransactional-repair',$4,now())`, driver.attempt, definition.ID, definition.SHA256, os.Getenv("WALNUTCMS_OPERATION_ID")); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	if err := driver.runNonTransactional(ctx, body, procedure); err != nil {
		return fmt.Errorf("partial migration remains fenced: %w", err)
	}
	if err := driver.reconcileCommittedAttempts(definition); err != nil {
		return err
	}
	if err := verifyMigrationReceipts(driver, catalog, head); err != nil {
		return err
	}
	return driver.postgres.SetVersion(head, false)
}

// Receipt and physical postconditions must be verified before this is called.
// The successful attempt stays applied; previous interrupted attempts remain
// in the audit history as failures, including after a crash during repair.
func (d *receiptDriver) reconcileCommittedAttempts(definition MigrationDefinition) error {
	ctx := context.Background()
	var conflicting bool
	if err := d.conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM migration_attempts
	 WHERE migration_id=$1 AND sha256<>$2 AND status IN ('running','needs_repair'))`, definition.ID, definition.SHA256).Scan(&conflicting); err != nil {
		return err
	}
	if conflicting {
		return errors.New("interrupted attempt checksum differs from the committed migration")
	}
	_, err := d.conn.ExecContext(ctx, `UPDATE migration_attempts SET status='failed',completed_at=now(),
	 error_message=COALESCE(error_message,'') || '; superseded by audited committed receipt repair'
	 WHERE migration_id=$1 AND sha256=$2 AND status IN ('running','needs_repair')`, definition.ID, definition.SHA256)
	return err
}
