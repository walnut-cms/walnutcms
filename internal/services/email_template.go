package services

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// emailPlace in an emailCopy subject, heading, or intro is replaced with the
// name of the site the message is about, or of the instance when there is none.
const emailPlace = "{place}"

// emailCopy is the text of one transactional email in one language. Values
// are plain text; the template escapes them.
type emailCopy struct {
	Subject string
	Heading string
	Intro   string
	Button  string
	// Footer is optional.
	Footer string
}

// emailLabels is the text every transactional email in one language shares.
type emailLabels struct {
	Account      string
	Site         string
	Requested    string
	LinkExpires  string
	CanBeUsed    string
	Once         string
	LinkFallback string
	// TimeLayout is a Go time layout. Go writes month names in English only, so
	// other languages need a numeric layout.
	TimeLayout string
}

type emailLanguage struct {
	Labels emailLabels
	Kinds  map[string]emailCopy
}

// emailStrings is the transactional email string table, keyed by dashboard
// locale. Every locale in DashboardLocales needs every label and kind;
// TestEmailStringsCoverDashboardLocales checks this. A recipient whose
// ui_locale has no entry gets the default locale.
var emailStrings = map[string]emailLanguage{
	models.DefaultLocaleCode: {
		Labels: emailLabels{
			Account: "Account", Site: "Site", Requested: "Requested", LinkExpires: "Link expires",
			CanBeUsed: "Can be used", Once: "Once",
			LinkFallback: "Button not working? Open this link instead:",
			TimeLayout:   "2 Jan 2006, 15:04 MST",
		},
		Kinds: map[string]emailCopy{
			models.EmailKindPasswordReset: {
				Subject: "Reset your password", Heading: "Reset your password",
				Intro:  "We got a request to reset your password. Check that the details look right, then choose a new one.",
				Button: "Reset password",
				Footer: "Didn’t ask for this? Ignore this email and your password stays the same.",
			},
			models.EmailKindEmailVerification: {
				Subject: "Verify your email", Heading: "Verify your email",
				Intro:  "Thanks for registering. Confirm that this email address is yours.",
				Button: "Verify email",
				Footer: "Didn’t register? You can ignore this email.",
			},
			models.EmailKindAccountApproved: {
				Subject: "Your account is approved", Heading: "Your account is approved",
				Intro:  "An administrator approved your account. You can sign in now.",
				Button: "Sign in",
			},
			models.EmailKindUserInvited: {
				Subject: "You’re invited to {place}", Heading: "You’re invited to {place}",
				Intro:  "An administrator created an account for you. Set a password to get started.",
				Button: "Set password",
				Footer: "Weren’t expecting this? You can ignore this email.",
			},
			models.EmailKindSiteAccessGranted: {
				Subject: "You now have access to {place}", Heading: "You now have access to {place}",
				Intro:  "An administrator added you to this site. Sign in to get started.",
				Button: "Sign in",
			},
		},
	},
}

//go:embed email_template.html
var transactionalEmailSource string

var transactionalEmailTemplate = template.Must(template.New("transactional").Funcs(template.FuncMap{
	// html/template strips comments, including the conditional ones that only
	// Outlook reads.
	"outlook": func(markup string) template.HTML {
		return template.HTML("<!--[if mso]>" + markup + "<![endif]-->")
	},
}).Parse(transactionalEmailSource))

// transactionalEmail is what one message says besides its translated copy.
type transactionalEmail struct {
	Kind     string
	Locale   string
	Instance string
	Account  string
	// Site is empty for messages that are not about one site.
	Site string
	URL  string
	// RequestedAt is zero for messages the recipient did not ask for.
	RequestedAt time.Time
	// LinkExpiresAt is zero for ordinary links. A link that expires also works
	// only once.
	LinkExpiresAt time.Time
}

type emailRow struct{ Label, Value string }

func (e transactionalEmail) rows(labels emailLabels) []emailRow {
	formatTime := func(at time.Time) string { return at.UTC().Format(labels.TimeLayout) }

	rows := []emailRow{{labels.Account, e.Account}}
	if e.Site != "" {
		rows = append(rows, emailRow{labels.Site, e.Site})
	}
	if !e.RequestedAt.IsZero() {
		rows = append(rows, emailRow{labels.Requested, formatTime(e.RequestedAt)})
	}
	if !e.LinkExpiresAt.IsZero() {
		rows = append(rows,
			emailRow{labels.LinkExpires, formatTime(e.LinkExpiresAt)},
			emailRow{labels.CanBeUsed, labels.Once})
	}
	return rows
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

// renderTransactionalEmail renders email in its locale, or in the default
// locale when that has no strings, and returns its subject and HTML body.
func renderTransactionalEmail(email transactionalEmail) (string, string, error) {
	locale := email.Locale
	text, ok := emailStrings[locale].Kinds[email.Kind]
	if !ok {
		locale = models.DefaultLocaleCode
		if text, ok = emailStrings[locale].Kinds[email.Kind]; !ok {
			return "", "", fmt.Errorf("unknown transactional email kind %q", email.Kind)
		}
	}
	labels := emailStrings[locale].Labels

	place := email.Site
	if place == "" {
		place = email.Instance
	}
	text = text.withPlace(place)

	var body bytes.Buffer
	if err := transactionalEmailTemplate.Execute(&body, map[string]any{
		"Lang": locale, "Copy": text, "Labels": labels, "Instance": email.Instance,
		"Rows": email.rows(labels), "URL": email.URL,
	}); err != nil {
		return "", "", err
	}
	return text.Subject, body.String(), nil
}
