package services

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

const (
	formEmailTTL = 24 * time.Hour

	// Anyone can submit a public form, so these limits keep a flood out of the
	// team's inboxes and stop the automatic reply from being used to email
	// strangers. The response itself is always stored. Submissions arriving at
	// the same moment can pass the hourly limit together, which keeps them from
	// waiting for each other.
	maxFormEmailsPerHour   = 200
	maxFormRepliesPerDay   = 3
	maxFormAnswerChars     = 2000
	maxInsertedAnswerChars = 100
)

// formEmailContext is one submission and the form it answers.
type formEmailContext struct {
	site    models.Site
	form    *models.Form
	schema  *FormSchema
	payload map[string]interface{}
	locale  string
}

// loadSubmissionEmail returns the form's emails, or nil when a submission
// sends none.
func loadSubmissionEmail(db *gorm.DB, form *models.Form) (*FormEmail, error) {
	email, err := LoadFormEmail(db, form.ID)
	if err != nil || (!email.Notify.Enabled && !email.Reply.Enabled) {
		return nil, err
	}
	// A plugin that is on but failing gets the message anyway: the outbox
	// retries it.
	var enabled bool
	if err := db.Model(&models.Plugin{}).Where("id = ?", plugins.EmailPluginID).
		Pluck("enabled", &enabled).Error; err != nil || !enabled {
		return nil, err
	}
	return email, nil
}

// queueSubmissionEmails queues what the form emails about response. Each email
// has its own savepoint, so a problem with one is logged and never costs the
// response or the other email.
func queueSubmissionEmails(tx *gorm.DB, form *models.Form, email *FormEmail, response *models.FormResponse) {
	attempt := func(what string, queue func(*gorm.DB, *formEmailContext) error) {
		if err := tx.Transaction(func(savepoint *gorm.DB) error {
			submission, err := newFormEmailContext(savepoint, form, response.Payload, response.LocaleCode)
			if err != nil {
				return err
			}
			return queue(savepoint, submission)
		}); err != nil {
			slog.Error("Failed to queue form email", "email", what, "form_id", form.ID, "response_id", response.ID, "error", err)
		}
	}
	if email.Notify.Enabled {
		attempt("notification", func(savepoint *gorm.DB, submission *formEmailContext) error {
			return submission.queueNotification(savepoint, &email.Notify, &email.Reply, response)
		})
	}
	if email.Reply.Enabled {
		attempt("reply", func(savepoint *gorm.DB, submission *formEmailContext) error {
			return submission.queueReply(savepoint, &email.Reply, response)
		})
	}
}

func newFormEmailContext(db *gorm.DB, form *models.Form, payload map[string]interface{}, locale *string) (*formEmailContext, error) {
	submission := &formEmailContext{form: form, payload: payload}
	if err := db.Select("id, name, domain").First(&submission.site, "id = ?", form.SiteID).Error; err != nil {
		return nil, err
	}
	var err error
	if submission.schema, err = ParseFormSchema(form.Schema); err != nil {
		return nil, err
	}
	if locale != nil {
		submission.locale = *locale
	}
	return submission, nil
}

func (c *formEmailContext) queueNotification(tx *gorm.DB, notify *FormEmailNotify, reply *FormEmailReply, response *models.FormResponse) error {
	if limited, err := c.overHourlyLimit(tx, models.EmailKindFormNotification); err != nil || limited {
		return err
	}
	envelope, locale, err := resolveFormRecipients(tx, c.site.ID, notify)
	if err != nil {
		return err
	}
	messages := envelope.messages()
	if len(messages) == 0 {
		slog.Warn("Form notification has nobody to go to", "form_id", c.form.ID)
		return nil
	}
	visitor := c.visitorAddress(reply.Field)
	subject, html, err := c.renderNotification(notify, visitor, locale, response.ID.String())
	if err != nil {
		return err
	}
	for _, message := range messages {
		if err := QueueSiteEmail(tx, QueuedSiteEmail{
			Kind: models.EmailKindFormNotification, SiteID: c.site.ID, FormID: &c.form.ID,
			To: message.To, Cc: message.Cc, Bcc: message.Bcc,
			ReplyTo: visitor, Subject: subject, HTML: html, ExpiresAt: time.Now().Add(formEmailTTL),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (c *formEmailContext) queueReply(tx *gorm.DB, reply *FormEmailReply, response *models.FormResponse) error {
	address, _ := c.payload[reply.Field].(string)
	if address == "" {
		return nil
	}
	if limited, err := c.overHourlyLimit(tx, models.EmailKindFormReply); err != nil || limited {
		return err
	}
	inbox := visitorInbox(address)
	if limited, err := c.overDailyReplyLimit(tx, inbox); err != nil || limited {
		return err
	}
	// Submissions with the same address take turns from here, so concurrent
	// ones cannot all pass the limit. Checking before as well keeps a flood
	// that is already over it from queuing up for the lock.
	if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "form_reply:"+c.site.ID+":"+inbox).Error; err != nil {
		return err
	}
	if limited, err := c.overDailyReplyLimit(tx, inbox); err != nil || limited {
		return err
	}
	subject, html, err := c.renderReply(tx, reply, address)
	if err != nil {
		return err
	}
	return QueueSiteEmail(tx, QueuedSiteEmail{
		Kind: models.EmailKindFormReply, SiteID: c.site.ID, FormID: &c.form.ID, To: []string{address}, VisitorInbox: inbox,
		ReplyTo: reply.ReplyTo, Subject: subject, HTML: html, ExpiresAt: time.Now().Add(formEmailTTL),
	})
}

// visitorInbox names the inbox address reaches, so that other spellings of it
// do not count as other people: mail to "name+tag@" arrives at "name@", and
// Gmail ignores dots too.
func visitorInbox(address string) string {
	address = strings.ToLower(address)
	at := strings.LastIndex(address, "@")
	if at < 0 {
		return address
	}
	name, _, _ := strings.Cut(address[:at], "+")
	domain := address[at+1:]
	if domain == "gmail.com" || domain == "googlemail.com" {
		name, domain = strings.ReplaceAll(name, ".", ""), "gmail.com"
	}
	return name + "@" + domain
}

func (c *formEmailContext) overDailyReplyLimit(tx *gorm.DB, inbox string) (bool, error) {
	var recent int64
	if err := tx.Model(&models.SiteEmailOutboxMessage{}).
		Where("site_id = ? AND kind = ? AND created_at >= ? AND visitor_inbox = ?", c.site.ID, models.EmailKindFormReply, time.Now().Add(-24*time.Hour), inbox).
		Count(&recent).Error; err != nil {
		return false, err
	}
	if recent < maxFormRepliesPerDay {
		return false, nil
	}
	slog.Info("Skipped an automatic reply: the address had its replies for today", "form_id", c.form.ID)
	return true, nil
}

func (c *formEmailContext) overHourlyLimit(tx *gorm.DB, kind string) (bool, error) {
	var recent int64
	if err := tx.Model(&models.SiteEmailOutboxMessage{}).
		Where("site_id = ? AND kind = ? AND created_at >= ? AND form_id = ?", c.site.ID, kind, time.Now().Add(-time.Hour), c.form.ID).
		Count(&recent).Error; err != nil {
		return false, err
	}
	if recent < maxFormEmailsPerHour {
		return false, nil
	}
	slog.Warn("Skipped a form email: the form reached its hourly limit", "kind", kind, "form_id", c.form.ID)
	return true, nil
}

// visitorAddress is where the team's answer should go: the field the
// automatic reply uses, or the first email field that was filled in.
func (c *formEmailContext) visitorAddress(preferred string) string {
	keys := []string{preferred}
	for _, field := range c.schema.Fields {
		keys = append(keys, field.Key)
	}
	for _, key := range keys {
		if field := c.schema.field(key); field == nil || field.Type != "email" {
			continue
		}
		if address, _ := c.payload[key].(string); address != "" {
			return address
		}
	}
	return ""
}

func (c *formEmailContext) renderNotification(notify *FormEmailNotify, visitor string, locale string, responseID string) (string, string, error) {
	cfg := GetConfig()
	if cfg == nil {
		return "", "", fmt.Errorf("application configuration unavailable")
	}
	locale, text, labels, err := emailCopyFor(locale, models.EmailKindFormNotification)
	if err != nil {
		return "", "", err
	}
	text = text.withPlace(c.form.Name)
	subject := text.Subject
	if notify.Subject != "" {
		subject = emailSubject(fillPlaceholders(notify.Subject, func(key string) string {
			return c.answer(key, labels, nil)
		}), text.Subject)
	}
	view := emailView{
		Lang: locale, Title: subject, Brand: c.site.Name, Logo: true, Heading: text.Heading,
		URL:    cfg.AppURL + "/forms",
		Button: text.Button, LinkFallback: labels.LinkFallback, Footer: text.Footer,
	}
	if responseID != "" {
		view.URL += "/" + c.form.ID.String() + "?site=" + url.QueryEscape(c.site.ID) + "&response=" + responseID
	}
	if visitor != "" {
		view.Intro = strings.ReplaceAll(text.Intro, emailVisitor, visitor)
	}
	if notify.IncludeAnswers {
		for _, field := range c.schema.Fields {
			if answer := c.answer(field.Key, labels, nil); answer != "" {
				view.Rows = append(view.Rows, emailRow{field.Label, truncateRunes(answer, maxFormAnswerChars)})
			}
		}
	}
	html, err := view.render()
	return subject, html, err
}

// renderReply renders the automatic reply in the visitor's language, falling
// back along the site's chain to the form's own text.
func (c *formEmailContext) renderReply(db *gorm.DB, reply *FormEmailReply, address string) (string, string, error) {
	chain, err := publicReadChain(db, c.site.ID, c.locale, false)
	if err != nil {
		return "", "", err
	}
	translations, err := loadFormTranslations(db, c.form.ID, chain)
	if err != nil {
		return "", "", err
	}
	subject := localizedText(chain, translations, func(t FormTranslationContent) string { return t.Reply.Subject }, reply.Subject)
	body := reply.Body
	for _, locale := range chain {
		if translated := translations[locale].Reply.Body; len(translated) > 0 {
			body = translated
			break
		}
	}
	optionLabel := func(field string, value string, base string) string {
		return localizedText(chain, translations, func(t FormTranslationContent) string { return t.Fields[field].Options[value] }, base)
	}

	locale := models.DefaultLocaleCode
	if len(chain) > 0 {
		locale = chain[0]
	}
	language, _, _ := strings.Cut(locale, "-")
	labels := emailStrings[language].Labels
	fill := func(text string) string {
		return fillPlaceholders(text, func(key string) string {
			return insertableAnswer(c.answer(key, labels, optionLabel), address)
		})
	}
	place := c.site.Name
	if c.site.Domain != "" {
		place = c.site.Domain
	}
	view := emailView{
		Lang: locale, Title: emailSubject(fill(subject), c.site.Name), Brand: c.site.Name,
		Body: renderEmailDocument(body, fill),
		// The notice is left out in a language it has not been translated to,
		// rather than shown in one the visitor may not read.
		Footer: nameEmailPlace(labels.VisitorNotice, place),
	}
	html, err := view.render()
	return view.Title, html, err
}

func fillPlaceholders(text string, answer func(key string) string) string {
	return placeholderPattern.ReplaceAllStringFunc(text, func(match string) string {
		return answer(match[1 : len(match)-1])
	})
}

// answer formats the visitor's answer to one field, as formatFormAnswer does.
func (c *formEmailContext) answer(key string, labels emailLabels, optionLabel func(field, value, base string) string) string {
	return formatFormAnswer(c.schema.field(key), c.payload[key], labels.Yes, labels.No, optionLabel)
}

// emailSubject makes text safe as a subject: one line, no control characters,
// and never empty.
func emailSubject(text string, fallback string) string {
	text = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)), " ")
	if text == "" {
		text = strings.Join(strings.Fields(fallback), " ")
	}
	return truncateRunes(text, maxFormEmailSubjectChars)
}

func truncateRunes(text string, limit int) string {
	if utf8.RuneCountInString(text) <= limit {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:limit])) + "…"
}

var hostPattern = regexp.MustCompile(`[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)+`)

// insertableAnswer limits what a visitor can put into an email that goes to
// whatever address they typed: a short line without links. Their own address
// stays, because the reader already has it.
func insertableAnswer(answer string, address string) string {
	if strings.EqualFold(answer, address) {
		return answer
	}
	words := slices.DeleteFunc(strings.Fields(answer), looksLikeLink)
	return truncateRunes(strings.Join(words, " "), maxInsertedAnswerChars)
}

// looksLikeLink reports whether a mail app could turn word into a link, which
// it does for anything that ends in a real domain name.
func looksLikeLink(word string) bool {
	word = strings.ToLower(word)
	if strings.Contains(word, "://") || strings.HasPrefix(word, "www.") {
		return true
	}
	return slices.ContainsFunc(hostPattern.FindAllString(word, -1), func(host string) bool {
		if ascii, err := idna.ToASCII(host); err == nil {
			host = ascii
		}
		// A suffix with a dot in it, such as github.io, is listed by its owner
		// rather than the registry. An unknown one is always a single label.
		suffix, registered := publicsuffix.PublicSuffix(host)
		return registered || strings.Contains(suffix, ".")
	})
}

// FormEmailDraft is a form as it is being edited, for previews and tests.
type FormEmailDraft struct {
	// Kind is "notify" or "reply".
	Kind string `json:"kind"`
	// Name and Schema are the form's, saved or not.
	Name   string                 `json:"name"`
	Schema map[string]interface{} `json:"schema"`
	Email  FormEmail              `json:"email"`
}

// RenderedEmail is one message as its reader sees it.
type RenderedEmail struct {
	Subject string `json:"subject"`
	HTML    string `json:"html"`
}

// RenderFormEmailDraft renders one of the draft's emails with sample answers.
// recipient stands in for the visitor.
func RenderFormEmailDraft(db *gorm.DB, siteID string, draft *FormEmailDraft, recipient *models.User) (*RenderedEmail, error) {
	schema, err := ParseFormSchema(draft.Schema)
	if err == nil {
		err = ValidateFormSchema(schema)
	}
	if err != nil {
		return nil, apperror.Invalid(err.Error())
	}
	submission, err := newFormEmailContext(db, &models.Form{SiteID: siteID, Name: draft.Name, Schema: draft.Schema},
		sampleAnswers(schema, recipient.Email), nil)
	if err != nil {
		return nil, err
	}
	rendered := &RenderedEmail{}
	switch draft.Kind {
	case "notify":
		draft.Email.Notify.Enabled = false
		if err := draft.Email.Notify.normalize(db); err != nil {
			return nil, err
		}
		if err := draft.Email.Notify.checkFields(schema); err != nil {
			return nil, err
		}
		rendered.Subject, rendered.HTML, err = submission.renderNotification(
			&draft.Email.Notify, submission.visitorAddress(draft.Email.Reply.Field), recipient.UILocale, "")
	case "reply":
		draft.Email.Reply.Enabled = true
		if err := draft.Email.Reply.normalize(); err != nil {
			return nil, err
		}
		if err := draft.Email.Reply.checkFields(schema); err != nil {
			return nil, err
		}
		rendered.Subject, rendered.HTML, err = submission.renderReply(db, &draft.Email.Reply, recipient.Email)
	default:
		return nil, apperror.Invalid(`kind must be "notify" or "reply"`)
	}
	return rendered, err
}

func sampleAnswers(schema *FormSchema, address string) map[string]interface{} {
	answers := make(map[string]interface{}, len(schema.Fields))
	for _, field := range schema.Fields {
		switch field.Type {
		case "email":
			answers[field.Key] = address
		case "phone":
			answers[field.Key] = "+1 555 0100"
		case "number":
			answers[field.Key] = float64(42)
		case "select":
			answers[field.Key] = field.Options[0].Value
		case "checkbox":
			answers[field.Key] = true
		case "date":
			answers[field.Key] = time.Now().UTC().Format(time.DateOnly)
		default:
			answers[field.Key] = field.Label
		}
	}
	return answers
}

// SendFormEmailTest sends one of the draft's emails to recipient only, right
// away, so the caller learns whether the provider took it.
func SendFormEmailTest(ctx context.Context, db *gorm.DB, site *models.Site, draft *FormEmailDraft, recipient *models.User) error {
	rendered, err := RenderFormEmailDraft(db, site.ID, draft, recipient)
	if err != nil {
		return err
	}
	return sendSiteTest(ctx, site, recipient, rendered)
}

func sendSiteTest(ctx context.Context, site *models.Site, recipient *models.User, email *RenderedEmail) error {
	err := sendEmailNow(ctx, plugins.EmailMessage{
		ID: uuid.NewString(), SiteID: site.ID, FromName: site.Name, To: []string{recipient.Email},
		Subject: email.Subject, HTML: email.HTML,
	})
	if err != nil {
		return &EmailTestError{Err: err}
	}
	return nil
}
