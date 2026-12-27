package models

import "time"

const (
	EmailKindPasswordReset     = "password_reset"
	EmailKindEmailVerification = "email_verification"
	EmailKindAccountApproved   = "account_approved"
	EmailKindUserInvited       = "user_invited"
	EmailKindSiteAccessGranted = "site_access_granted"

	EmailOutboxStatusPending = "pending"
	EmailOutboxStatusSending = "sending"
	EmailOutboxStatusSent    = "sent"
	EmailOutboxStatusFailed  = "failed"
)

// EmailOutboxMessage is a transactional email queued in the same transaction
// as the state it announces, then delivered with retries. Bodies can carry
// one-time links, so they are stored encrypted and cleared once finished.
type EmailOutboxMessage struct {
	ID            string     `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID        string     `json:"user_id" gorm:"type:uuid;not null;index:idx_email_outbox_user_kind,priority:1"`
	Kind          string     `json:"kind" gorm:"type:varchar(32);not null;index:idx_email_outbox_user_kind,priority:2;check:chk_email_outbox_kind,kind IN ('password_reset','email_verification','account_approved','user_invited','site_access_granted')"`
	Recipient     string     `json:"recipient" gorm:"not null"`
	Subject       string     `json:"subject" gorm:"not null"`
	Body          string     `json:"-" gorm:"type:text;not null;default:''"`
	Status        string     `json:"status" gorm:"type:varchar(16);not null;default:'pending';index:idx_email_outbox_due,priority:1;check:chk_email_outbox_status,status IN ('pending','sending','sent','failed')"`
	Attempts      int        `json:"attempts" gorm:"not null;default:0;check:chk_email_outbox_attempts,attempts >= 0"`
	NextAttemptAt time.Time  `json:"next_attempt_at" gorm:"not null;default:now();index:idx_email_outbox_due,priority:2"`
	LockedBy      string     `json:"-" gorm:"type:varchar(64);not null;default:''"`
	LockedUntil   *time.Time `json:"-"`
	ExpiresAt     time.Time  `json:"expires_at" gorm:"not null"`
	LastError     string     `json:"last_error" gorm:"not null;default:''"`
	FinishedAt    *time.Time `json:"finished_at,omitempty" gorm:"index:idx_email_outbox_finished"`
	CreatedAt     time.Time  `json:"created_at" gorm:"not null;index:idx_email_outbox_user_kind,priority:3,sort:desc"`
	UpdatedAt     time.Time  `json:"updated_at" gorm:"not null"`

	User User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
}

func (EmailOutboxMessage) TableName() string { return "email_outbox_messages" }
