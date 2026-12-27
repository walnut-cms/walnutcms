package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	EmailKindPasswordReset     = "password_reset"
	EmailKindEmailVerification = "email_verification"
	EmailKindAccountApproved   = "account_approved"
	EmailKindUserInvited       = "user_invited"
	EmailKindSiteAccessGranted = "site_access_granted"
	EmailKindFormNotification  = "form_notification"
	EmailKindFormReply         = "form_reply"

	EmailOutboxStatusPending = "pending"
	EmailOutboxStatusSending = "sending"
	EmailOutboxStatusSent    = "sent"
	EmailOutboxStatusFailed  = "failed"
)

// EmailOutboxMessage is a transactional email queued in the same transaction
// as the state it announces, then delivered with retries. Bodies can carry
// one-time links, so they are stored encrypted and cleared once finished.
type EmailOutboxMessage struct {
	ID string `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	// UserID is set for a message about someone's account, and SiteID for one
	// sent on behalf of a site. Every message has exactly one of them.
	UserID    *string    `json:"user_id,omitempty" gorm:"type:uuid;index:idx_email_outbox_user_kind,priority:1;check:chk_email_outbox_owner,num_nonnulls(user_id, site_id) = 1"`
	SiteID    *string    `json:"site_id,omitempty" gorm:"index:idx_email_outbox_site_kind,priority:1"`
	FormID    *uuid.UUID `json:"form_id,omitempty" gorm:"type:uuid;index:idx_email_outbox_form"`
	Kind      string     `json:"kind" gorm:"type:varchar(32);not null;index:idx_email_outbox_user_kind,priority:2;index:idx_email_outbox_site_kind,priority:2;check:chk_email_outbox_kind,kind IN ('password_reset','email_verification','account_approved','user_invited','site_access_granted','form_notification','form_reply')"`
	Recipient string     `json:"recipient" gorm:"not null"`
	// MoreRecipients are the To addresses after Recipient.
	MoreRecipients JSONStringSlice `json:"more_recipients,omitempty" gorm:"type:jsonb;not null;default:'[]'"`
	Cc             JSONStringSlice `json:"cc,omitempty" gorm:"type:jsonb;not null;default:'[]'"`
	Bcc            JSONStringSlice `json:"bcc,omitempty" gorm:"type:jsonb;not null;default:'[]'"`
	// ReplyTo replaces the sender's own reply address when set.
	ReplyTo       string     `json:"reply_to,omitempty" gorm:"not null;default:''"`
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
	CreatedAt     time.Time  `json:"created_at" gorm:"not null;index:idx_email_outbox_user_kind,priority:3,sort:desc;index:idx_email_outbox_site_kind,priority:3,sort:desc"`
	UpdatedAt     time.Time  `json:"updated_at" gorm:"not null"`

	User *User `json:"-" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	Site *Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Form *Form `json:"-" gorm:"foreignKey:FormID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (EmailOutboxMessage) TableName() string { return "email_outbox_messages" }
