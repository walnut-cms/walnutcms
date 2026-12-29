package services

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	// maxFormFields caps the number of distinct keys accepted in a submission.
	maxFormFields = 100
	// maxFormFieldKeyLen and maxFormFieldValueLen bound individual field sizes so
	// a single submission (already under the 1 MiB body cap) cannot store one
	// enormous value or absurdly long keys.
	maxFormFieldKeyLen   = 256
	maxFormFieldValueLen = 64 * 1024
)

var ErrFormValidation = errors.New("form validation failed")

// FormValidationError explains one rejected submission. Reason is a stable
// code frontends translate for visitors; Field names the field it concerns,
// when there is one.
type FormValidationError struct {
	Field   string
	Reason  string
	client  error
	message string
}

func (e *FormValidationError) Error() string { return "form validation failed: " + e.message }

// Unwrap exposes ErrFormValidation for errors.Is and the client-facing error
// for apperror.As, so GraphQL returns the message too.
func (e *FormValidationError) Unwrap() []error { return []error{ErrFormValidation, e.client} }

func formError(field string, reason string, message string) error {
	return &FormValidationError{
		Field: field, Reason: reason, message: message,
		client: apperror.WithCode(apperror.KindInvalid, reason, "form validation failed: "+message),
	}
}

var ErrFormClosed = apperror.Forbidden("form is not accepting submissions")

type PublicFormSubmissionResult struct {
	ID          string    `json:"id"`
	SubmittedAt time.Time `json:"submitted_at"`
}

func findPublicForm(db *gorm.DB, siteID string, formIDParam string) (*models.Form, error) {
	var form models.Form
	query := db.Where("site_id = ?", siteID)
	if _, err := uuid.Parse(formIDParam); err == nil {
		query = query.Where("id = ?", formIDParam)
	} else {
		query = query.Where("slug = ?", formIDParam)
	}
	if err := query.First(&form).Error; err != nil {
		return nil, err
	}
	return &form, nil
}

// SubmitPublicForm stores a visitor's response. locale, when given, is the
// site locale the visitor submitted in.
func SubmitPublicForm(siteID string, formIDParam string, locale string, payload map[string]interface{}, meta map[string]interface{}) (*PublicFormSubmissionResult, error) {
	db := database.GetDB()
	found, err := findPublicForm(db, siteID, formIDParam)
	if err != nil {
		return nil, err
	}
	form := *found
	var localeCode *string
	if locale = strings.TrimSpace(locale); locale != "" {
		set, err := LoadSiteLocaleSet(db, siteID)
		if err != nil {
			return nil, err
		}
		resolved, err := set.Resolve(locale)
		if err != nil {
			return nil, err
		}
		localeCode = &resolved
	}

	if !form.IsActive {
		return nil, ErrFormClosed
	}

	if payload == nil {
		payload = make(map[string]interface{})
	}
	if meta == nil {
		meta = make(map[string]interface{})
	}

	isSpam := false
	if honeypot, _ := form.Settings["honeypot_field"].(string); honeypot != "" {
		if val, exists := payload[honeypot]; exists {
			switch typed := val.(type) {
			case nil:
			case string:
				isSpam = typed != ""
			default:
				isSpam = true
			}
			delete(payload, honeypot)
		}
	}

	if err := validateFormPayload(&form, payload); err != nil {
		return nil, err
	}

	now := time.Now()
	formResponse := models.FormResponse{
		FormID:      form.ID,
		SiteID:      siteID,
		Payload:     models.JSONMap(payload),
		Meta:        models.JSONMap(meta),
		IsSpam:      isSpam,
		SubmittedAt: now,
		LocaleCode:  localeCode,
	}

	var email *FormEmail
	if !isSpam {
		if email, err = loadSubmissionEmail(db, &form); err != nil {
			slog.Error("Failed to load form email settings", "form_id", form.ID, "error", err)
		}
	}
	if email == nil {
		err = db.Create(&formResponse).Error
	} else {
		err = db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Create(&formResponse).Error; err != nil {
				return err
			}
			queueSubmissionEmails(tx, &form, email, &formResponse)
			return nil
		})
	}
	if err != nil {
		return nil, err
	}

	return &PublicFormSubmissionResult{
		ID:          formResponse.ID.String(),
		SubmittedAt: formResponse.SubmittedAt,
	}, nil
}

// validateFormPayload enforces hard size/count limits on every submission,
// rejects keys not declared in the form's field schema, requires all fields
// marked required, and validates and normalizes each value per field type.
// Forms without a configured schema reject every submission.
func validateFormPayload(form *models.Form, payload map[string]interface{}) error {
	if len(payload) > maxFormFields {
		return formError("", "too_many_fields", fmt.Sprintf("too many fields (max %d)", maxFormFields))
	}
	for key, value := range payload {
		if len(key) > maxFormFieldKeyLen {
			return formError("", "field_name_too_long", "field name too long")
		}
		if str, ok := value.(string); ok && len(str) > maxFormFieldValueLen {
			return formError(key, "value_too_large", fmt.Sprintf("value for %q is too large", key))
		}
	}

	schema, err := ParseFormSchema(form.Schema)
	if err != nil || len(schema.Fields) == 0 {
		return formError("", "form_not_configured", "form has no fields configured")
	}

	fieldByKey := make(map[string]FormField, len(schema.Fields))
	for _, field := range schema.Fields {
		fieldByKey[field.Key] = field
	}
	for key := range payload {
		if _, ok := fieldByKey[key]; !ok {
			return formError(key, "unknown_field", fmt.Sprintf("unknown field %q", key))
		}
	}

	for _, field := range schema.Fields {
		value, exists := payload[field.Key]
		if !exists {
			if field.Required {
				return formError(field.Key, "required", fmt.Sprintf("missing required field %q", field.Key))
			}
			continue
		}
		if isEmptyValue(value) {
			if field.Required {
				return formError(field.Key, "required", fmt.Sprintf("missing required field %q", field.Key))
			}
			delete(payload, field.Key)
			continue
		}
		normalized, err := validateFormFieldValue(field, value)
		if err != nil {
			return err
		}
		payload[field.Key] = normalized
	}
	return nil
}

const maxFormTextChars = 1000

// validateFormFieldValue checks a single submitted value against its field
// definition and returns the normalized value to store (e.g. numeric strings
// become numbers).
func validateFormFieldValue(field FormField, value interface{}) (interface{}, error) {
	switch field.Type {
	case "text":
		str, ok := value.(string)
		if !ok || utf8.RuneCountInString(str) > maxFormTextChars {
			return nil, formError(field.Key, "invalid_text", fmt.Sprintf("field %q must be text (max %d characters)", field.Key, maxFormTextChars))
		}
		return str, nil
	case "textarea":
		str, ok := value.(string)
		if !ok {
			return nil, formError(field.Key, "invalid_text", fmt.Sprintf("field %q must be text", field.Key))
		}
		return str, nil
	case "email":
		str, ok := value.(string)
		if !ok || utf8.RuneCountInString(str) > 320 {
			return nil, formError(field.Key, "invalid_email", fmt.Sprintf("field %q must be a valid email address", field.Key))
		}
		addr, err := mail.ParseAddress(str)
		if err != nil || addr.Address != str {
			return nil, formError(field.Key, "invalid_email", fmt.Sprintf("field %q must be a valid email address", field.Key))
		}
		return str, nil
	case "phone":
		str, ok := value.(string)
		if !ok || !phonePattern.MatchString(str) || !phoneDigitCountOK(str) {
			return nil, formError(field.Key, "invalid_phone", fmt.Sprintf("field %q must be a valid phone number", field.Key))
		}
		return str, nil
	case "number":
		var number float64
		switch v := value.(type) {
		case float64:
			number = v
		case float32:
			number = float64(v)
		case int:
			number = float64(v)
		case int8:
			number = float64(v)
		case int16:
			number = float64(v)
		case int32:
			number = float64(v)
		case int64:
			number = float64(v)
		case uint:
			number = float64(v)
		case uint8:
			number = float64(v)
		case uint16:
			number = float64(v)
		case uint32:
			number = float64(v)
		case uint64:
			number = float64(v)
		case string:
			parsed, err := strconv.ParseFloat(v, 64)
			if err != nil {
				return nil, formError(field.Key, "invalid_number", fmt.Sprintf("field %q must be a number", field.Key))
			}
			number = parsed
		default:
			return nil, formError(field.Key, "invalid_number", fmt.Sprintf("field %q must be a number", field.Key))
		}
		if math.IsNaN(number) || math.IsInf(number, 0) {
			return nil, formError(field.Key, "invalid_number", fmt.Sprintf("field %q must be a number", field.Key))
		}
		return number, nil
	case "select":
		str, ok := value.(string)
		if ok {
			for _, option := range field.Options {
				if option.Value == str {
					return str, nil
				}
			}
		}
		return nil, formError(field.Key, "invalid_option", fmt.Sprintf("field %q must be one of the allowed options", field.Key))
	case "checkbox":
		checked, ok := value.(bool)
		if !ok {
			return nil, formError(field.Key, "invalid_checkbox", fmt.Sprintf("field %q must be true or false", field.Key))
		}
		if field.Required && !checked {
			return nil, formError(field.Key, "must_be_checked", fmt.Sprintf("field %q must be checked", field.Key))
		}
		return checked, nil
	case "date":
		str, ok := value.(string)
		if !ok {
			return nil, formError(field.Key, "invalid_date", fmt.Sprintf("field %q must be a date in YYYY-MM-DD format", field.Key))
		}
		if _, err := time.Parse("2006-01-02", str); err != nil {
			return nil, formError(field.Key, "invalid_date", fmt.Sprintf("field %q must be a date in YYYY-MM-DD format", field.Key))
		}
		return str, nil
	default:
		return nil, formError(field.Key, "unsupported_type", fmt.Sprintf("field %q has unsupported type", field.Key))
	}
}

// phonePattern allows international formats: digits with an optional leading
// plus and common separators.
var phonePattern = regexp.MustCompile(`^[+0-9().\-\s]{5,32}$`)

func phoneDigitCountOK(str string) bool {
	digits := 0
	for _, r := range str {
		if r >= '0' && r <= '9' {
			digits++
		}
	}
	return digits >= 5 && digits <= 15
}

func isEmptyValue(value interface{}) bool {
	switch v := value.(type) {
	case nil:
		return true
	case string:
		return strings.TrimSpace(v) == ""
	default:
		return false
	}
}
