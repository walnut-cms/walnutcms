package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Form struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	SiteID      string    `json:"site_id" gorm:"not null;index:idx_forms_site_created,priority:1;uniqueIndex:idx_forms_site_slug,priority:1"`
	Name        string    `json:"name" gorm:"not null"`
	Slug        string    `json:"slug" gorm:"not null;uniqueIndex:idx_forms_site_slug,priority:2"`
	Description string    `json:"description,omitempty" gorm:"not null;default:''"`
	IsActive    bool      `json:"is_active" gorm:"not null"`
	Schema      JSONMap   `json:"schema,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	Settings    JSONMap   `json:"settings,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	CreatedAt   time.Time `json:"created_at" gorm:"not null;index:idx_forms_site_created,priority:2,sort:desc"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`

	Site      Site           `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Responses []FormResponse `json:"-" gorm:"foreignKey:FormID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (Form) TableName() string {
	return "forms"
}

type FormResponse struct {
	ID          uuid.UUID `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	FormID      uuid.UUID `json:"form_id" gorm:"type:uuid;not null;index:idx_form_responses_form_submitted,priority:1;index:idx_form_responses_form_unread,priority:1,where:read_at IS NULL"`
	SiteID      string    `json:"site_id" gorm:"not null;index:idx_form_responses_site_submitted,priority:1"`
	Payload     JSONMap   `json:"payload" gorm:"type:jsonb;not null"`
	Meta        JSONMap   `json:"meta,omitempty" gorm:"type:jsonb;not null;default:'{}'"`
	IsSpam      bool      `json:"is_spam" gorm:"not null;default:false;index:idx_form_responses_spam_submitted,priority:1"`
	SubmittedAt time.Time `json:"submitted_at" gorm:"not null;index:idx_form_responses_form_submitted,priority:2,sort:desc;index:idx_form_responses_site_submitted,priority:2,sort:desc;index:idx_form_responses_spam_submitted,priority:2;index:idx_form_responses_form_unread,priority:2,sort:desc,where:read_at IS NULL"`
	// ReadAt is when someone on the team first opened or marked the response
	// read. Read state is shared by everyone who can see the form; nil means
	// unread.
	ReadAt *time.Time `json:"read_at" gorm:"default:null"`
	// LocaleCode is the site locale the visitor submitted in, when the
	// frontend sent one. It has no foreign key so that deleting a locale
	// keeps old responses readable.
	LocaleCode *string `json:"locale,omitempty" gorm:"column:locale_code"`

	Form Form `json:"-" gorm:"foreignKey:FormID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
	Site Site `json:"-" gorm:"foreignKey:SiteID;constraint:OnUpdate:CASCADE,OnDelete:CASCADE"`
}

func (FormResponse) TableName() string {
	return "form_responses"
}

func (f *Form) BeforeUpdate(_ *gorm.DB) error {
	f.UpdatedAt = time.Now()
	return nil
}
