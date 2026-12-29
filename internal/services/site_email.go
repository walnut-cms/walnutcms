package services

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
)

// EmailTestError is why a test email could not be sent. Its message comes
// from the provider and is meant for the person who set it up.
type EmailTestError struct{ Err error }

func (e *EmailTestError) Error() string { return e.Err.Error() }
func (e *EmailTestError) Unwrap() error { return e.Err }

// SiteEmailFailure is the last delivery problem of a site's email.
type SiteEmailFailure struct {
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// SiteEmailSettings is how a site sends email and whether that works.
type SiteEmailSettings struct {
	*plugins.SiteEmail
	// AutoReplies is true when a form of the site answers visitors, which
	// makes a sender apart from the system email worthwhile.
	AutoReplies bool `json:"auto_replies"`
	// LastFailure is set while the site's latest message could not be
	// delivered and the settings have not changed since.
	LastFailure *SiteEmailFailure `json:"last_failure,omitempty"`
}

func LoadSiteEmailSettings(db *gorm.DB, manager *plugins.Manager, siteID string) (*SiteEmailSettings, error) {
	email, err := manager.SiteEmail(siteID)
	if err != nil {
		return nil, err
	}
	settings := &SiteEmailSettings{SiteEmail: email}
	if err := db.Raw(`SELECT EXISTS (
		SELECT 1 FROM form_email_settings JOIN forms ON forms.id = form_email_settings.form_id
		WHERE forms.site_id = ? AND forms.is_active AND form_email_settings.reply_enabled)`, siteID).
		Scan(&settings.AutoReplies).Error; err != nil {
		return nil, err
	}
	var latest models.SiteEmailOutboxMessage
	err = db.Select("last_error, updated_at").
		Where("site_id = ? AND attempts > 0 AND status <> ?", siteID, models.EmailOutboxStatusSending).
		Order("updated_at DESC").First(&latest).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return settings, nil
	}
	if err != nil {
		return nil, err
	}
	if latest.LastError != "" && (email.UpdatedAt == nil || latest.UpdatedAt.After(*email.UpdatedAt)) {
		settings.LastFailure = &SiteEmailFailure{Message: latest.LastError, At: latest.UpdatedAt}
	}
	return settings, nil
}

// SendSiteEmailTest sends a short message through the site's saved setup to
// recipient, right away.
func SendSiteEmailTest(ctx context.Context, site *models.Site, recipient *models.User) error {
	locale := recipient.UILocale
	if _, ok := emailStrings[locale]; !ok {
		locale = models.DefaultLocaleCode
	}
	labels := emailStrings[locale].Labels
	subject := nameEmailPlace(labels.TestSubject, site.Name)
	html, err := emailView{
		Lang: locale, Title: subject, Brand: site.Name, Logo: true,
		Heading: subject, Intro: nameEmailPlace(labels.TestIntro, site.Name),
	}.render()
	if err != nil {
		return err
	}
	return sendSiteTest(ctx, site, recipient, &RenderedEmail{Subject: subject, HTML: html})
}
