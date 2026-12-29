package services

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/walnut-cms/walnutcms/internal/models"
)

// emailPlace is replaced with what the message is about: the site, or the
// instance when there is none, or the form in a form notification.
const emailPlace = "{place}"

// emailVisitor in a form notification's intro is replaced with the visitor's
// address.
const emailVisitor = "{visitor}"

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
	Yes          string
	No           string
	// VisitorNotice tells a visitor why they got an automatic reply.
	VisitorNotice string
	TestSubject   string
	TestIntro     string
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
			Yes:          "Yes", No: "No",
			VisitorNotice: "You got this because this address was entered in a form on {place}. If that wasn’t you, ignore this email.",
			TestSubject:   "Test email from {place}",
			TestIntro:     "Email works. Messages from {place} are sent with this setup.",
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
			models.EmailKindFormNotification: {
				Subject: "New response to {place}", Heading: "New response to {place}",
				Intro:  "Reply to this email to write to {visitor}.",
				Button: "Open response",
				Footer: "You get this because this form notifies your team. An editor can change that in the form’s settings.",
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

// A longer label or value reads better with the value under the label than
// beside it.
const (
	maxEmailRowLabelChars = 28
	maxEmailRowValueChars = 60
)

func (r emailRow) Stacked() bool {
	return utf8.RuneCountInString(r.Label) > maxEmailRowLabelChars ||
		utf8.RuneCountInString(r.Value) > maxEmailRowValueChars || strings.Contains(r.Value, "\n")
}

func (r emailRow) Lines() []string { return strings.Split(r.Value, "\n") }

// emailView is what the shared email template shows. Body replaces the
// heading, rows and button.
type emailView struct {
	Lang  string
	Title string
	Brand string
	// Logo shows the WalnutCMS mark. Email to visitors leaves it out.
	Logo         bool
	Body         template.HTML
	Heading      string
	Intro        string
	Rows         []emailRow
	URL          string
	Button       string
	LinkFallback string
	Footer       string
}

func (v emailView) render() (string, error) {
	var html bytes.Buffer
	err := transactionalEmailTemplate.Execute(&html, v)
	return html.String(), err
}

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
	for _, text := range []*string{&c.Subject, &c.Heading, &c.Intro} {
		*text = nameEmailPlace(*text, place)
	}
	return c
}

func nameEmailPlace(text string, place string) string {
	return strings.ReplaceAll(text, emailPlace, strings.Join(strings.Fields(place), " "))
}

// emailCopyFor returns the kind's text in locale, or in the default locale
// when that has no strings, and the locale it used.
func emailCopyFor(locale string, kind string) (string, emailCopy, emailLabels, error) {
	text, ok := emailStrings[locale].Kinds[kind]
	if !ok {
		locale = models.DefaultLocaleCode
		if text, ok = emailStrings[locale].Kinds[kind]; !ok {
			return "", emailCopy{}, emailLabels{}, fmt.Errorf("unknown transactional email kind %q", kind)
		}
	}
	return locale, text, emailStrings[locale].Labels, nil
}

// renderTransactionalEmail renders email in its locale, or in the default
// locale when that has no strings, and returns its subject and HTML body.
func renderTransactionalEmail(email transactionalEmail) (string, string, error) {
	locale, text, labels, err := emailCopyFor(email.Locale, email.Kind)
	if err != nil {
		return "", "", err
	}

	place := email.Site
	if place == "" {
		place = email.Instance
	}
	text = text.withPlace(place)

	html, err := emailView{
		Lang: locale, Title: text.Subject, Brand: email.Instance, Logo: true,
		Heading: text.Heading, Intro: text.Intro, Rows: email.rows(labels),
		URL: email.URL, Button: text.Button, LinkFallback: labels.LinkFallback, Footer: text.Footer,
	}.render()
	return text.Subject, html, err
}
