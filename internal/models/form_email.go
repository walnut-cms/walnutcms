package models

import (
	"time"

	"github.com/google/uuid"
)

// FormEmailSettings is what a form emails when someone submits it: a
// notification to the team and an automatic reply to the visitor. A form
// without a row sends nothing.
type FormEmailSettings struct {
	FormID               uuid.UUID `json:"-" gorm:"type:uuid;primaryKey"`
	NotifyEnabled        bool      `json:"-" gorm:"not null"`
	NotifySubject        string    `json:"-" gorm:"not null;default:''"`
	NotifyIncludeAnswers bool      `json:"-" gorm:"not null"`
	ReplyEnabled         bool      `json:"-" gorm:"not null"`
	// ReplyField is the key of the email field that holds the visitor's address.
	ReplyField string `json:"-" gorm:"not null;default:''"`
	// ReplyToAddress receives the visitor's answer to the automatic reply.
	ReplyToAddress string `json:"-" gorm:"not null;default:''"`
	ReplySubject   string `json:"-" gorm:"not null;default:''"`
	// ReplyBody is a TipTap document limited to the nodes an email can show.
	ReplyBody JSONMap   `json:"-" gorm:"type:jsonb;not null;default:'{}'"`
	CreatedAt time.Time `json:"-" gorm:"not null"`
	UpdatedAt time.Time `json:"-" gorm:"not null"`

	Form       Form                 `json:"-" gorm:"foreignKey:FormID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Recipients []FormEmailRecipient `json:"-" gorm:"foreignKey:FormID;references:FormID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (FormEmailSettings) TableName() string { return "form_email_settings" }

const (
	FormEmailFieldTo  = "to"
	FormEmailFieldCc  = "cc"
	FormEmailFieldBcc = "bcc"
)

// FormEmailRecipient is one entry of a notification's To, CC or BCC: a role
// on the site, one person, or a plain address.
type FormEmailRecipient struct {
	ID       uuid.UUID `json:"-" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	FormID   uuid.UUID `json:"-" gorm:"type:uuid;not null;index:idx_form_email_recipients_form,priority:1"`
	Field    string    `json:"-" gorm:"type:varchar(3);not null;check:chk_form_email_recipients_field,field IN ('to','cc','bcc')"`
	Position int       `json:"-" gorm:"not null;index:idx_form_email_recipients_form,priority:2"`
	RoleKey  *string   `json:"-" gorm:"index;check:chk_form_email_recipients_target,num_nonnulls(role_key, user_id, address) = 1"`
	UserID   *string   `json:"-" gorm:"type:uuid;index"`
	Address  *string   `json:"-"`

	Role *Role `json:"-" gorm:"foreignKey:RoleKey;references:Key;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	User *User `json:"-" gorm:"foreignKey:UserID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (FormEmailRecipient) TableName() string { return "form_email_recipients" }
