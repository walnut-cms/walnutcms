package models

import "time"

// DeviceProofReplay is the shared, short-lived replay record for a signed
// admin request. The digest avoids persisting the client-supplied proof ID.
// DeviceProofReplay has no foreign key to its session. Every signed admin
// request inserts one row, and a foreign key would make each insert lock the
// session row and check it. Rows of a deleted session can never match again
// and expire with the rest within minutes.
type DeviceProofReplay struct {
	SessionID   string    `json:"-" gorm:"type:uuid;primaryKey"`
	ProofDigest []byte    `json:"-" gorm:"type:bytea;primaryKey"`
	ExpiresAt   time.Time `json:"-" gorm:"not null;index:idx_device_proof_replays_expiry"`
}

func (DeviceProofReplay) TableName() string {
	return "device_proof_replays"
}
