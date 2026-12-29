package models

import (
	"encoding/json"
	"errors"
	"time"
)

type Setting struct {
	Key         string    `json:"key" gorm:"primaryKey"`
	Value       JSONValue `json:"value" gorm:"type:jsonb;not null"`
	Description string    `json:"description,omitempty" gorm:"not null;default:''"`
	UpdatedAt   time.Time `json:"updated_at" gorm:"not null"`
	UpdatedBy   *string   `json:"updated_by,omitempty" gorm:"type:uuid"`

	Updater *User `json:"-" gorm:"foreignKey:UpdatedBy;constraint:OnDelete:SET NULL"`
}

func (Setting) TableName() string {
	return "settings"
}

type JSONValue struct {
	Data interface{}
}

func (j JSONValue) Value() (interface{}, error) {
	if j.Data == nil {
		return nil, nil
	}
	return json.Marshal(j.Data)
}

func (j *JSONValue) Scan(value interface{}) error {
	if value == nil {
		j.Data = nil
		return nil
	}

	bytes, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed")
	}

	return json.Unmarshal(bytes, &j.Data)
}

func (j JSONValue) MarshalJSON() ([]byte, error) {
	return json.Marshal(j.Data)
}

func (j *JSONValue) UnmarshalJSON(data []byte) error {
	return json.Unmarshal(data, &j.Data)
}

type AuditLog struct {
	ID         string    `json:"id" gorm:"type:uuid;default:gen_random_uuid();primaryKey"`
	UserID     *string   `json:"user_id,omitempty" gorm:"type:uuid;index:idx_audit_logs_user"`
	Action     string    `json:"action" gorm:"not null"`
	EntityType string    `json:"entity_type" gorm:"not null;index:idx_audit_logs_entity,priority:1"`
	EntityID   string    `json:"entity_id,omitempty" gorm:"not null;default:'';index:idx_audit_logs_entity,priority:2"`
	SiteID     *string   `json:"site_id,omitempty" gorm:"index:idx_audit_logs_site,priority:1"`
	OldValues  JSONValue `json:"old_values,omitempty" gorm:"type:jsonb"`
	NewValues  JSONValue `json:"new_values,omitempty" gorm:"type:jsonb"`
	IPAddress  string    `json:"ip_address,omitempty" gorm:"not null;default:''"`
	UserAgent  string    `json:"user_agent,omitempty" gorm:"not null;default:''"`
	CreatedAt  time.Time `json:"created_at" gorm:"not null;index:idx_audit_logs_created,sort:desc;index:idx_audit_logs_site,priority:2,sort:desc"`

	User *User `json:"user,omitempty" gorm:"foreignKey:UserID;constraint:OnDelete:SET NULL"`
	Site *Site `json:"site,omitempty" gorm:"foreignKey:SiteID;constraint:OnDelete:SET NULL"`
}

func (AuditLog) TableName() string {
	return "audit_logs"
}

const (
	AuditActionCreate    = "create"
	AuditActionUpdate    = "update"
	AuditActionDelete    = "delete"
	AuditActionLogin     = "login"
	AuditActionLogout    = "logout"
	AuditActionApprove   = "approve"
	AuditActionReject    = "reject"
	AuditActionArchive   = "archive"
	AuditActionRestore   = "restore"
	AuditActionPublish   = "publish"
	AuditActionUnpublish = "unpublish"
	// AuditActionExportResponses records a download of a form's responses.
	AuditActionExportResponses = "export_responses"
)
