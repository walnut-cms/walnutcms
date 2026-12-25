package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	deviceProofReplayLifetime = 3 * time.Minute
)

// RecordDeviceProofWithDB atomically records a proof ID in PostgreSQL. The composite
// primary key makes exactly one API replica accept a captured signed request.
func RecordDeviceProofWithDB(db *gorm.DB, sessionID, proofID string, now time.Time) (bool, error) {
	if db == nil {
		return false, errors.New("device-proof replay database is unavailable")
	}
	if strings.TrimSpace(sessionID) == "" || strings.TrimSpace(proofID) == "" {
		return false, errors.New("device-proof replay identity is incomplete")
	}

	digest := sha256.Sum256([]byte(proofID))
	replay := models.DeviceProofReplay{
		SessionID:   sessionID,
		ProofDigest: digest[:],
		ExpiresAt:   now.Add(deviceProofReplayLifetime),
	}
	// One statement is already atomic; skipping GORM's wrapping transaction
	// saves two round trips on every signed admin request.
	result := db.Session(&gorm.Session{SkipDefaultTransaction: true}).
		Clauses(clause.OnConflict{DoNothing: true}).Create(&replay)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected == 1, nil
}

// CleanupExpiredDeviceProofs runs only in elected worker housekeeping.
func CleanupExpiredDeviceProofs(ctx context.Context, db *gorm.DB, now time.Time) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		result := db.WithContext(ctx).Exec(`DELETE FROM device_proof_replays WHERE (session_id, proof_digest) IN (
			SELECT session_id, proof_digest FROM device_proof_replays WHERE expires_at <= ? ORDER BY expires_at LIMIT ?
		)`, now, retentionCleanupBatchSize)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected < retentionCleanupBatchSize {
			return nil
		}
	}
}
