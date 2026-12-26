package services

import (
	"bytes"
	"errors"
	"fmt"
	"html/template"
	"strings"
	"sync"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrEmailExists                   = errors.New("email already exists")
	ErrRegistrationEmailRequired     = errors.New("email delivery is required for registration")
	ErrInvalidPasswordResetToken     = errors.New("invalid or expired password reset token")
	ErrInvalidEmailVerificationToken = errors.New("invalid or expired email verification token")
	ErrAdminBootstrapRequired        = errors.New("initial administrator must be bootstrapped")
)

const registrationAdvisoryLock int64 = 0x57414c4e5554 // "WALNUT"

var appConfig *config.Config
var configOnce sync.Once

func InitConfig(cfg *config.Config) {
	configOnce.Do(func() {
		appConfig = cfg
	})
}

func GetConfig() *config.Config {
	return appConfig
}

func ResetConfigForTests() {
	appConfig = nil
	configOnce = sync.Once{}
}

// EmailService reports whether transactional email can be delivered. Messages
// are never sent inline; they are queued with QueueEmail and delivered by
// RunEmailOutbox.
type EmailService struct{}

func (s *EmailService) IsConfigured() bool {
	manager := plugins.Get()
	if manager == nil {
		return false
	}
	return manager.IsEmailConfigured()
}

// emailResendCooldown limits how often anonymous requests can queue another
// message of the same kind for one account.
const emailResendCooldown = time.Minute

const (
	passwordResetTokenTTL     = time.Hour
	userInvitationTokenTTL    = 7 * 24 * time.Hour
	emailVerificationTokenTTL = 24 * time.Hour
	accountNoticeEmailTTL     = 24 * time.Hour
)

// emailPlace in an emailCopy subject, heading, or intro is replaced with the
// name of the site or instance the message is about.
const emailPlace = "{place}"

// emailCopy is the text of one transactional email in one language. Values
// are plain text; the template escapes them.
type emailCopy struct {
	Subject string
	Heading string
	// Greeting is a fmt format with one %s for the recipient's name.
	Greeting string
	Intro    string
	Button   string
	Footer   string
	SignOff  string
	Team     string
}

// emailStrings is the transactional email string table, keyed by dashboard
// locale and then email kind. Every locale in DashboardLocales needs every
// kind; TestEmailStringsCoverDashboardLocales checks this. A recipient whose
// ui_locale has no entry gets the default locale.
var emailStrings = map[string]map[string]emailCopy{
	models.DefaultLocaleCode: {
		models.EmailKindPasswordReset: {
			Subject: "Reset Your Password", Heading: "Password Reset Request", Greeting: "Hello %s,",
			Intro:   "We received a request to reset your password. Click the button below to create a new password:",
			Button:  "Reset Password",
			Footer:  "This link will expire in 1 hour. If you didn't request this, you can safely ignore this email.",
			SignOff: "Best regards,", Team: "The WalnutCMS Team",
		},
		models.EmailKindEmailVerification: {
			Subject: "Verify Your Email Address", Heading: "Verify Your Email Address", Greeting: "Hello %s,",
			Intro:  "Thank you for registering. Please verify your email address by clicking the button below:",
			Button: "Verify Email", Footer: "This link will expire in 24 hours.",
			SignOff: "Best regards,", Team: "The WalnutCMS Team",
		},
		models.EmailKindAccountApproved: {
			Subject: "Your Account Has Been Approved", Heading: "Your Account Has Been Approved", Greeting: "Hello %s,",
			Intro:  "Great news! Your account has been approved by an administrator. You can now log in and start using the CMS.",
			Button: "Log In", SignOff: "Best regards,", Team: "The WalnutCMS Team",
		},
		models.EmailKindUserInvited: {
			Subject: "You've Been Invited to {place}", Heading: "You've Been Invited to {place}", Greeting: "Hello %s,",
			Intro:   "An administrator has created an account for you on {place}. Click the button below to set your password and get started:",
			Button:  "Set Your Password",
			Footer:  "This link will expire in 7 days. If you weren't expecting this invitation, you can safely ignore this email.",
			SignOff: "Best regards,", Team: "The WalnutCMS Team",
		},
		models.EmailKindSiteAccessGranted: {
			Subject: "You Now Have Access to {place}", Heading: "You Now Have Access to {place}", Greeting: "Hello %s,",
			Intro:  "An administrator has given you access to {place}. Log in to start working on it.",
			Button: "Log In", SignOff: "Best regards,", Team: "The WalnutCMS Team",
		},
	},
}

// emailButtonColors are per kind, not per language.
var emailButtonColors = map[string]template.CSS{
	models.EmailKindPasswordReset:     "#007bff",
	models.EmailKindEmailVerification: "#28a745",
	models.EmailKindAccountApproved:   "#28a745",
	models.EmailKindUserInvited:       "#007bff",
	models.EmailKindSiteAccessGranted: "#28a745",
}

var transactionalEmailTemplate = template.Must(template.New("transactional").Parse(`<!DOCTYPE html>
<html lang="{{.Lang}}">
<head><meta charset="UTF-8"></head>
<body style="font-family: Arial, sans-serif; max-width: 600px; margin: 0 auto; padding: 20px;">
	<h2 style="color: #333;">{{.Copy.Heading}}</h2>
	<p>{{.Greeting}}</p>
	<p>{{.Copy.Intro}}</p>
	<p style="margin: 30px 0;">
		<a href="{{.URL}}" style="background-color: {{.Color}}; color: white; padding: 12px 24px; text-decoration: none; border-radius: 4px; display: inline-block;">{{.Copy.Button}}</a>
	</p>{{if .Copy.Footer}}
	<p>{{.Copy.Footer}}</p>{{end}}
	<p>{{.Copy.SignOff}}<br>{{.Copy.Team}}</p>
</body>
</html>`))

// emailCopyFor returns the copy of kind in locale, falling back to the
// default locale.
func emailCopyFor(kind, locale string) (string, emailCopy, bool) {
	if text, ok := emailStrings[locale][kind]; ok {
		return locale, text, true
	}
	text, ok := emailStrings[models.DefaultLocaleCode][kind]
	return models.DefaultLocaleCode, text, ok
}

// withPlace fills in emailPlace. Whitespace is collapsed because the subject
// must be a single line.
func (c emailCopy) withPlace(place string) emailCopy {
	place = strings.Join(strings.Fields(place), " ")
	for _, text := range []*string{&c.Subject, &c.Heading, &c.Intro} {
		*text = strings.ReplaceAll(*text, emailPlace, place)
	}
	return c
}

// renderTransactionalEmail renders kind in the recipient's locale and returns
// its subject and HTML body.
func renderTransactionalEmail(kind, locale, name, place, url string) (string, string, error) {
	lang, text, ok := emailCopyFor(kind, locale)
	if !ok {
		return "", "", fmt.Errorf("unknown transactional email kind %q", kind)
	}
	text = text.withPlace(place)
	var body bytes.Buffer
	err := transactionalEmailTemplate.Execute(&body, map[string]any{
		"Lang": lang, "Copy": text, "Greeting": fmt.Sprintf(text.Greeting, name),
		"URL": url, "Color": emailButtonColors[kind],
	})
	if err != nil {
		return "", "", err
	}
	return text.Subject, body.String(), nil
}

// queueAccountEmail renders a transactional email for user with a link to
// path under the configured app URL and queues it in tx. place is empty for
// kinds whose copy does not name one.
func queueAccountEmail(tx *gorm.DB, kind string, user *models.User, place, path string, expiresAt time.Time) error {
	cfg := GetConfig()
	if cfg == nil {
		return fmt.Errorf("application configuration unavailable")
	}
	name := user.Name
	if name == "" {
		name = strings.Split(user.Email, "@")[0]
	}
	subject, html, err := renderTransactionalEmail(kind, user.UILocale, name, place, cfg.AppURL+path)
	if err != nil {
		return err
	}
	return QueueEmail(tx, QueuedEmail{
		Kind: kind, UserID: user.ID, Recipient: user.Email,
		Subject: subject, HTML: html, ExpiresAt: expiresAt,
	})
}

// QueueAccountApprovedEmail queues the approval notice in the caller's
// transaction so it is sent only if the approval commits.
func QueueAccountApprovedEmail(tx *gorm.DB, user *models.User) error {
	return queueAccountEmail(tx, models.EmailKindAccountApproved, user, "", "/login", time.Now().Add(accountNoticeEmailTTL))
}

// QueueSiteAccessGrantedEmail tells user they were added to site. It does
// nothing for people the message would mislead: super admins, who already
// reach every site, and accounts that cannot sign in.
func QueueSiteAccessGrantedEmail(tx *gorm.DB, user *models.User, site *models.Site) error {
	if user.Role == string(models.RoleSuperAdmin) {
		return nil
	}
	policy, err := ReadAccountAccessPolicy(tx)
	if err != nil {
		return err
	}
	if policy.Check(user) != AccountAccessAllowed {
		return nil
	}
	return queueAccountEmail(tx, models.EmailKindSiteAccessGranted, user, site.Name, "/login", time.Now().Add(accountNoticeEmailTTL))
}

// QueueUserInvitation queues a one-time link that lets user set their first
// password. It replaces every earlier link. The message names the user's site,
// or the instance when they have none or several. The caller holds a row lock
// on the user, or created it, in tx.
func QueueUserInvitation(tx *gorm.DB, user *models.User, instanceName string) error {
	var siteNames []string
	if err := tx.Model(&models.UserSite{}).
		Joins("JOIN sites ON sites.id = user_sites.site_id").
		Where("user_sites.user_id = ?", user.ID).
		Limit(2).Pluck("sites.name", &siteNames).Error; err != nil {
		return err
	}
	place := instanceName
	if len(siteNames) == 1 {
		place = siteNames[0]
	}

	now := time.Now()
	if err := consumePasswordResetTokens(tx, user.ID, now); err != nil {
		return err
	}
	if err := withdrawQueuedEmails(tx, user.ID, models.EmailKindUserInvited, now); err != nil {
		return err
	}
	invitation, token, err := createPasswordResetToken(tx, user.ID, now, userInvitationTokenTTL)
	if err != nil {
		return err
	}
	return queueAccountEmail(tx, models.EmailKindUserInvited, user, place, "/reset-password?token="+token+"&invite=1", invitation.ExpiresAt)
}

func CreatePasswordResetToken(userID string) (*models.PasswordResetToken, string, error) {
	return createPasswordResetToken(database.DB, userID, time.Now(), passwordResetTokenTTL)
}

// consumePasswordResetTokens ends every outstanding link that can set the
// account's password, including invitations.
func consumePasswordResetTokens(tx *gorm.DB, userID string, now time.Time) error {
	return tx.Model(&models.PasswordResetToken{}).
		Where("user_id = ? AND used_at IS NULL", userID).
		Update("used_at", now).Error
}

func createPasswordResetToken(tx *gorm.DB, userID string, now time.Time, ttl time.Duration) (*models.PasswordResetToken, string, error) {
	token, err := cmscrypto.RandomToken(32)
	if err != nil {
		return nil, "", err
	}

	resetToken := &models.PasswordResetToken{
		UserID:    userID,
		TokenHash: cmscrypto.HashSHA256Hex(token),
		ExpiresAt: now.Add(ttl),
	}

	if err := tx.Create(resetToken).Error; err != nil {
		return nil, "", err
	}

	return resetToken, token, nil
}

// RequestPasswordReset issues a reset link for the account and queues its
// email in one transaction. Unknown addresses and repeats within the cooldown
// are accepted without effect, so callers return the same response for every
// address.
func RequestPasswordReset(normalizedEmail string) error {
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("email = ?", normalizedEmail).First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}
		now := time.Now()
		recent, err := emailQueuedSince(tx, user.ID, models.EmailKindPasswordReset, now.Add(-emailResendCooldown))
		if err != nil || recent {
			return err
		}
		resetToken, token, err := createPasswordResetToken(tx, user.ID, now, passwordResetTokenTTL)
		if err != nil {
			return err
		}
		return queueAccountEmail(tx, models.EmailKindPasswordReset, &user, "", "/reset-password?token="+token, resetToken.ExpiresAt)
	})
}

func CreateEmailVerificationToken(userID string) (*models.EmailVerificationToken, string, error) {
	token, err := cmscrypto.RandomToken(32)
	if err != nil {
		return nil, "", err
	}

	var verifyToken *models.EmailVerificationToken
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&user, "id = ?", userID).Error; err != nil {
			return err
		}
		if user.IsVerified || !user.IsActive {
			return ErrInvalidEmailVerificationToken
		}

		created, replaceErr := replaceEmailVerificationToken(tx, user.ID, token, time.Now())
		verifyToken = created
		return replaceErr
	})
	if err != nil {
		return nil, "", err
	}

	return verifyToken, token, nil
}

// QueueEmailVerification replaces the account's verification link and queues
// it in one transaction.
func QueueEmailVerification(userID string) error {
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&user, "id = ?", userID).Error; err != nil {
			return err
		}
		if user.IsVerified || !user.IsActive {
			return ErrInvalidEmailVerificationToken
		}
		return issueEmailVerification(tx, &user, time.Now())
	})
}

// ResendEmailVerification serves anonymous resend requests and registration
// retries for an active, unverified account. A still-valid link is replaced
// only after the cooldown, so retries cannot flood the inbox, while a lost or
// failed message never leaves the account waiting for the link to expire.
// Callers return the same response for every outcome.
func ResendEmailVerification(normalizedEmail string) error {
	return database.DB.Transaction(func(tx *gorm.DB) error {
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("email = ? AND is_verified = FALSE AND is_active = TRUE", normalizedEmail).
			First(&user).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil
			}
			return err
		}

		now := time.Now()
		var activeTokens int64
		if err := tx.Model(&models.EmailVerificationToken{}).
			Where("user_id = ? AND expires_at > ? AND used_at IS NULL", user.ID, now).
			Count(&activeTokens).Error; err != nil {
			return err
		}
		if activeTokens > 0 {
			recent, err := emailQueuedSince(tx, user.ID, models.EmailKindEmailVerification, now.Add(-emailResendCooldown))
			if err != nil || recent {
				return err
			}
		}
		return issueEmailVerification(tx, &user, now)
	})
}

// issueEmailVerification replaces every earlier link, so undelivered messages
// carrying them are withdrawn before the new one is queued.
func issueEmailVerification(tx *gorm.DB, user *models.User, now time.Time) error {
	token, err := cmscrypto.RandomToken(32)
	if err != nil {
		return err
	}
	verifyToken, err := replaceEmailVerificationToken(tx, user.ID, token, now)
	if err != nil {
		return err
	}
	if err := withdrawQueuedEmails(tx, user.ID, models.EmailKindEmailVerification, now); err != nil {
		return err
	}
	return queueAccountEmail(tx, models.EmailKindEmailVerification, user, "", "/verify-email?token="+token, verifyToken.ExpiresAt)
}

func replaceEmailVerificationToken(tx *gorm.DB, userID, token string, now time.Time) (*models.EmailVerificationToken, error) {
	if err := InvalidateEmailVerificationTokens(tx, userID); err != nil {
		return nil, err
	}

	verifyToken := &models.EmailVerificationToken{
		UserID:    userID,
		TokenHash: cmscrypto.HashSHA256Hex(token),
		ExpiresAt: now.Add(emailVerificationTokenTTL),
	}
	if err := tx.Create(verifyToken).Error; err != nil {
		return nil, err
	}
	return verifyToken, nil
}

// ResetPasswordWithToken consumes a reset token and updates the password in a
// single transaction. The row lock makes the token strictly single-use even
// when multiple reset requests arrive concurrently. All other outstanding
// reset tokens for the account are consumed at the same time.
func ResetPasswordWithToken(token, password string) (*models.User, error) {
	var updated models.User
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		now := time.Now()
		// Find the owner first, then lock user -> token, matching password
		// changes and invitations. Recheck validity after acquiring the locks.
		usable := tx.Where("token_hash = ? AND expires_at > ? AND used_at IS NULL", cmscrypto.HashSHA256Hex(token), now).
			Session(&gorm.Session{})
		var resetToken models.PasswordResetToken
		if err := usable.First(&resetToken).Error; err != nil {
			return ErrInvalidPasswordResetToken
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&updated, "id = ?", resetToken.UserID).Error; err != nil {
			return fmt.Errorf("user not found")
		}
		if err := usable.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&models.PasswordResetToken{}).Error; err != nil {
			return ErrInvalidPasswordResetToken
		}
		if err := updated.SetPassword(password); err != nil {
			return err
		}
		updated.MustChangePassword = false
		if err := tx.Select("password_hash", "must_change_password", "updated_at").Save(&updated).Error; err != nil {
			return err
		}

		if err := consumePasswordResetTokens(tx, updated.ID, now); err != nil {
			return err
		}
		if err := tx.Delete(&models.UserLoginChallenge{}, "user_id = ?", updated.ID).Error; err != nil {
			return err
		}
		return RevokeSessionsForUser(tx, updated.ID)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

// InvalidateEmailVerificationTokens consumes outstanding links in the caller's
// transaction when verification or authentication state changes.
func InvalidateEmailVerificationTokens(tx *gorm.DB, userID string) error {
	return tx.Model(&models.EmailVerificationToken{}).
		Where("user_id = ? AND used_at IS NULL", userID).
		Update("used_at", time.Now()).Error
}

// ConsumeEmailVerificationToken only verifies email ownership. It never issues
// sessions or grants recent authentication, even if verification is optional.
func ConsumeEmailVerificationToken(token string) error {
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		// Find the owner first, then lock user -> token, matching token creation
		// and administrator updates. Recheck validity after acquiring the locks.
		var verifyToken models.EmailVerificationToken
		if err := tx.Where("token_hash = ?", cmscrypto.HashSHA256Hex(token)).
			First(&verifyToken).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ErrInvalidEmailVerificationToken
			}
			return err
		}
		var user models.User
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&user, "id = ?", verifyToken.UserID).Error; err != nil {
			return err
		}
		if user.IsVerified || !user.IsActive {
			return ErrInvalidEmailVerificationToken
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&verifyToken, "id = ?", verifyToken.ID).Error; err != nil {
			return err
		}
		if verifyToken.UsedAt != nil || !verifyToken.ExpiresAt.After(time.Now()) {
			return ErrInvalidEmailVerificationToken
		}
		user.IsVerified = true
		if err := tx.Model(&user).Select("is_verified", "updated_at").Updates(&user).Error; err != nil {
			return err
		}
		return InvalidateEmailVerificationTokens(tx, user.ID)
	})
}

// CreateRegisteredUser creates an ordinary self-registered account. Ownership
// of an empty instance is exclusively claimed through a one-time setup token.
func CreateRegisteredUser(user *models.User, allowRegistration bool) error {
	if user == nil {
		return fmt.Errorf("user is required")
	}

	return database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", registrationAdvisoryLock).Error; err != nil {
			return err
		}

		var existing int64
		if err := tx.Model(&models.User{}).Where("email = ?", user.Email).Count(&existing).Error; err != nil {
			return err
		}
		if existing > 0 {
			return ErrEmailExists
		}

		var count int64
		if err := tx.Model(&models.User{}).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return ErrAdminBootstrapRequired
		}
		if !allowRegistration {
			return ErrRegistrationEmailRequired
		}
		return tx.Create(user).Error
	})
}
