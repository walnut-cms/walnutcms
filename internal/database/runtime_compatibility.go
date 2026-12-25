package database

import (
	"errors"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
)

type runtimeCompatibilityStamp struct {
	DatabaseID, TimelineID                          string
	ControllerReleaseVersion, ControllerBuildCommit string
	ControllerOperationID                           string
	Generation                                      int64
	SchemaContract, MigrationHead                   uint
	Dirty                                           bool
}

type runtimeCompatibilityValidation struct {
	DB    *gorm.DB
	Stamp runtimeCompatibilityStamp
}

func compatibilityStamp(state models.SchemaCompatibilityState, head uint) runtimeCompatibilityStamp {
	return runtimeCompatibilityStamp{
		DatabaseID: state.DatabaseID.String(), TimelineID: state.TimelineID.String(),
		ControllerReleaseVersion: state.ControllerReleaseVersion, ControllerBuildCommit: state.ControllerBuildCommit,
		ControllerOperationID: state.ControllerOperationID, Generation: state.Generation,
		SchemaContract: state.SchemaContract, MigrationHead: head,
	}
}

// CheckRuntimeCompatibility is the lightweight readiness check. Full ledger,
// signatures and physical schema checks run at startup, admission reopening,
// and explicit diagnostics. A changed generation cannot reuse that validation.
func CheckRuntimeCompatibility() error {
	db := GetDB()
	if db == nil {
		return errors.New("database is not connected")
	}
	runtimeRelease.RLock()
	validated := runtimeRelease.validated
	runtimeRelease.RUnlock()
	if validated.DB != db {
		return checkSchemaVersionThrottled()
	}
	var current runtimeCompatibilityStamp
	result := db.Raw(`SELECT s.database_id,s.timeline_id,s.controller_release_version,s.controller_build_commit,
	 s.controller_operation_id,s.generation,s.schema_contract,m.version AS migration_head,m.dirty
	 FROM schema_compatibility_states s CROSS JOIN schema_migrations m WHERE s.id='global'`).Scan(&current)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 || current != validated.Stamp {
		return errors.New("database compatibility changed since process validation")
	}
	return nil
}

// Readiness probes call CheckRuntimeCompatibility frequently. While the full
// validation keeps failing, reuse its result briefly instead of repeating the
// complete ledger check for every probe.
const failedCompatibilityRetryInterval = 5 * time.Second

var failedCompatibilityCheck struct {
	sync.Mutex
	at  time.Time
	err error
}

func checkSchemaVersionThrottled() error {
	failedCompatibilityCheck.Lock()
	defer failedCompatibilityCheck.Unlock()
	if failedCompatibilityCheck.err != nil && time.Since(failedCompatibilityCheck.at) < failedCompatibilityRetryInterval {
		return failedCompatibilityCheck.err
	}
	err := CheckSchemaVersion()
	failedCompatibilityCheck.at, failedCompatibilityCheck.err = time.Now(), err
	return err
}
