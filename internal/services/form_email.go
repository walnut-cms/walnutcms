package services

import (
	"errors"
	"net/mail"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
)

const (
	maxFormEmailTargets      = 50
	maxFormEmailSubjectChars = 200
	maxEmailAddressChars     = 320
)

const (
	FormEmailTargetRole    = "role"
	FormEmailTargetUser    = "user"
	FormEmailTargetAddress = "address"
)

// FormEmailTarget is one entry of a notification's To, CC or BCC. Value is a
// role key, a user ID or an address, depending on Type.
type FormEmailTarget struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// FormEmailNotify tells the team about a new response.
type FormEmailNotify struct {
	Enabled bool `json:"enabled"`
	// Subject may contain placeholders. Empty means the built-in subject.
	Subject        string            `json:"subject"`
	IncludeAnswers bool              `json:"include_answers"`
	To             []FormEmailTarget `json:"to"`
	Cc             []FormEmailTarget `json:"cc"`
	Bcc            []FormEmailTarget `json:"bcc"`
}

// FormEmailReply answers the visitor automatically.
type FormEmailReply struct {
	Enabled bool `json:"enabled"`
	// Field is the key of the email field that holds the visitor's address.
	Field string `json:"field"`
	// ReplyTo receives what the visitor answers. Empty means the sender's own
	// reply address.
	ReplyTo string                 `json:"reply_to"`
	Subject string                 `json:"subject"`
	Body    map[string]interface{} `json:"body"`
}

// FormEmail is everything a form emails when someone submits it.
type FormEmail struct {
	Notify FormEmailNotify `json:"notify"`
	Reply  FormEmailReply  `json:"reply"`
}

func defaultFormEmail() *FormEmail {
	return &FormEmail{
		Notify: FormEmailNotify{
			IncludeAnswers: true,
			To:             []FormEmailTarget{}, Cc: []FormEmailTarget{}, Bcc: []FormEmailTarget{},
		},
		Reply: FormEmailReply{Body: map[string]interface{}{}},
	}
}

// LoadFormEmail returns the form's email settings, or the defaults, with
// everything off, when it has none.
func LoadFormEmail(db *gorm.DB, formID uuid.UUID) (*FormEmail, error) {
	email := defaultFormEmail()
	var row models.FormEmailSettings
	err := db.Preload("Recipients", func(query *gorm.DB) *gorm.DB { return query.Order("position") }).
		First(&row, "form_id = ?", formID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return email, nil
	}
	if err != nil {
		return nil, err
	}
	email.Notify.Enabled = row.NotifyEnabled
	email.Notify.Subject = row.NotifySubject
	email.Notify.IncludeAnswers = row.NotifyIncludeAnswers
	email.Reply = FormEmailReply{
		Enabled: row.ReplyEnabled, Field: row.ReplyField, ReplyTo: row.ReplyToAddress,
		Subject: row.ReplySubject, Body: row.ReplyBody,
	}
	for _, recipient := range row.Recipients {
		target := FormEmailTarget{}
		switch {
		case recipient.RoleKey != nil:
			target = FormEmailTarget{FormEmailTargetRole, *recipient.RoleKey}
		case recipient.UserID != nil:
			target = FormEmailTarget{FormEmailTargetUser, *recipient.UserID}
		case recipient.Address != nil:
			target = FormEmailTarget{FormEmailTargetAddress, *recipient.Address}
		}
		list := email.Notify.list(recipient.Field)
		*list = append(*list, target)
	}
	return email, nil
}

var formEmailFields = []string{models.FormEmailFieldTo, models.FormEmailFieldCc, models.FormEmailFieldBcc}

func (n *FormEmailNotify) list(field string) *[]FormEmailTarget {
	switch field {
	case models.FormEmailFieldCc:
		return &n.Cc
	case models.FormEmailFieldBcc:
		return &n.Bcc
	default:
		return &n.To
	}
}

// SaveFormEmail replaces the form's email settings. Call Normalize first.
func SaveFormEmail(tx *gorm.DB, formID uuid.UUID, email *FormEmail) error {
	now := time.Now()
	row := models.FormEmailSettings{
		FormID:        formID,
		NotifyEnabled: email.Notify.Enabled, NotifySubject: email.Notify.Subject,
		NotifyIncludeAnswers: email.Notify.IncludeAnswers,
		ReplyEnabled:         email.Reply.Enabled, ReplyField: email.Reply.Field, ReplyToAddress: email.Reply.ReplyTo,
		ReplySubject: email.Reply.Subject, ReplyBody: models.JSONMap(email.Reply.Body),
		CreatedAt: now, UpdatedAt: now,
	}
	if err := tx.Omit(clause.Associations).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "form_id"}},
		DoUpdates: clause.AssignmentColumns([]string{
			"notify_enabled", "notify_subject", "notify_include_answers", "reply_enabled", "reply_field",
			"reply_to_address", "reply_subject", "reply_body", "updated_at",
		}),
	}).Create(&row).Error; err != nil {
		return err
	}
	if err := tx.Where("form_id = ?", formID).Delete(&models.FormEmailRecipient{}).Error; err != nil {
		return err
	}
	var recipients []models.FormEmailRecipient
	for _, field := range formEmailFields {
		for _, target := range *email.Notify.list(field) {
			recipient := models.FormEmailRecipient{FormID: formID, Field: field, Position: len(recipients)}
			value := target.Value
			switch target.Type {
			case FormEmailTargetRole:
				recipient.RoleKey = &value
			case FormEmailTargetUser:
				recipient.UserID = &value
			default:
				recipient.Address = &value
			}
			recipients = append(recipients, recipient)
		}
	}
	if len(recipients) == 0 {
		return nil
	}
	return tx.Omit(clause.Associations).Create(&recipients).Error
}

// Normalize trims the settings, drops repeated recipients and checks them
// against the form's fields. What is turned off may stay incomplete, so a
// draft can be saved.
func (e *FormEmail) Normalize(db *gorm.DB, schema *FormSchema) error {
	if err := e.Notify.normalize(db); err != nil {
		return err
	}
	if err := e.Reply.normalize(); err != nil {
		return err
	}
	return e.CheckFields(schema)
}

// CheckFields reports an email that is on and uses a field the form does not
// have.
func (e *FormEmail) CheckFields(schema *FormSchema) error {
	if e.Notify.Enabled {
		if err := e.Notify.checkFields(schema); err != nil {
			return err
		}
	}
	if e.Reply.Enabled {
		return e.Reply.checkFields(schema)
	}
	return nil
}

func (n *FormEmailNotify) checkFields(schema *FormSchema) error {
	return checkPlaceholders("the notification subject", n.Subject, schema)
}

func (r *FormEmailReply) checkFields(schema *FormSchema) error {
	if field := schema.field(r.Field); field == nil || field.Type != "email" {
		return apperror.Invalid("the automatic reply needs one of the form's email fields to send to")
	}
	return checkReplyPlaceholders(r.Subject, r.Body, schema)
}

func (n *FormEmailNotify) normalize(db *gorm.DB) error {
	var err error
	if n.Subject, err = normalizeEmailSubject(n.Subject); err != nil {
		return err
	}
	var roleKeys, userIDs []string
	seen := map[FormEmailTarget]bool{}
	for _, field := range formEmailFields {
		list := n.list(field)
		kept := make([]FormEmailTarget, 0, len(*list))
		for _, target := range *list {
			target.Value = strings.TrimSpace(target.Value)
			switch target.Type {
			case FormEmailTargetRole:
				roleKeys = append(roleKeys, target.Value)
			case FormEmailTargetUser:
				if uuid.Validate(target.Value) != nil {
					return apperror.Invalid("a notification recipient is not a valid user")
				}
				userIDs = append(userIDs, target.Value)
			case FormEmailTargetAddress:
				if target.Value, err = normalizeEmailAddress(target.Value); err != nil {
					return err
				}
			default:
				return apperror.Invalidf("recipient type must be %s, %s or %s", FormEmailTargetRole, FormEmailTargetUser, FormEmailTargetAddress)
			}
			if !seen[target] {
				seen[target] = true
				kept = append(kept, target)
			}
		}
		*list = kept
	}
	if len(seen) > maxFormEmailTargets {
		return apperror.Invalidf("a form can notify at most %d recipients", maxFormEmailTargets)
	}
	if err := requireAll(db.Model(&models.Role{}), "key", roleKeys, "role"); err != nil {
		return err
	}
	if err := requireAll(db.Model(&models.User{}), "id", userIDs, "user"); err != nil {
		return err
	}
	if n.Enabled && len(n.To) == 0 {
		return apperror.Invalid("the team notification needs at least one recipient in To")
	}
	return nil
}

// requireAll reports a value that names no row of the model behind query.
func requireAll(query *gorm.DB, column string, values []string, what string) error {
	slices.Sort(values)
	values = slices.Compact(values)
	if len(values) == 0 {
		return nil
	}
	var found int64
	if err := query.Where(clause.IN{Column: clause.Column{Name: column}, Values: anySlice(values)}).Count(&found).Error; err != nil {
		return err
	}
	if found != int64(len(values)) {
		return apperror.Invalidf("a notification recipient names a %s that does not exist", what)
	}
	return nil
}

func anySlice(values []string) []interface{} {
	result := make([]interface{}, len(values))
	for i, value := range values {
		result[i] = value
	}
	return result
}

func (r *FormEmailReply) normalize() error {
	var err error
	r.Field = strings.TrimSpace(r.Field)
	if r.ReplyTo = strings.TrimSpace(r.ReplyTo); r.ReplyTo != "" {
		if r.ReplyTo, err = normalizeEmailAddress(r.ReplyTo); err != nil {
			return err
		}
	}
	if r.Subject, r.Body, err = normalizeReplyText(r.Subject, r.Body); err != nil {
		return err
	}
	if !r.Enabled {
		return nil
	}
	if r.Subject == "" {
		return apperror.Invalid("the automatic reply needs a subject")
	}
	if strings.TrimSpace(emailDocumentText(r.Body)) == "" {
		return apperror.Invalid("the automatic reply needs a message")
	}
	return nil
}

func normalizeReplyText(subject string, body map[string]interface{}) (string, map[string]interface{}, error) {
	subject, err := normalizeEmailSubject(subject)
	if err != nil {
		return "", nil, err
	}
	if len(body) == 0 {
		return subject, map[string]interface{}{}, nil
	}
	return subject, body, validateEmailDocument(body)
}

func checkReplyPlaceholders(subject string, body map[string]interface{}, schema *FormSchema) error {
	if err := checkPlaceholders("the automatic reply's subject", subject, schema); err != nil {
		return err
	}
	return checkPlaceholders("the automatic reply", emailDocumentText(body), schema)
}

func normalizeEmailSubject(subject string) (string, error) {
	subject = strings.Join(strings.Fields(subject), " ")
	if utf8.RuneCountInString(subject) > maxFormEmailSubjectChars {
		return "", apperror.Invalidf("an email subject can have at most %d characters", maxFormEmailSubjectChars)
	}
	return subject, nil
}

func normalizeEmailAddress(address string) (string, error) {
	parsed, err := mail.ParseAddress(address)
	if err != nil || parsed.Address != address || utf8.RuneCountInString(address) > maxEmailAddressChars {
		return "", apperror.Invalidf("%q is not an email address", address)
	}
	return strings.ToLower(address), nil
}

func (s *FormSchema) field(key string) *FormField {
	for i := range s.Fields {
		if s.Fields[i].Key == key {
			return &s.Fields[i]
		}
	}
	return nil
}

// placeholderPattern matches {field_key}, which an email replaces with the
// visitor's answer to that field.
var placeholderPattern = regexp.MustCompile(`\{([a-z0-9_]+)\}`)

// canInsertAnswer reports whether a field's answer fits inside a sentence.
// The dashboard offers the same field types.
func canInsertAnswer(field *FormField) bool {
	return field.Type != "textarea" && field.Type != "checkbox"
}

func checkPlaceholders(where string, text string, schema *FormSchema) error {
	for _, match := range placeholderPattern.FindAllStringSubmatch(text, -1) {
		field := schema.field(match[1])
		if field == nil {
			return apperror.Invalidf("%s uses %s, but the form has no such field", where, match[0])
		}
		if !canInsertAnswer(field) {
			return apperror.Invalidf("%s cannot use %s: long text and checkbox answers do not fit in a sentence", where, match[0])
		}
	}
	return nil
}
