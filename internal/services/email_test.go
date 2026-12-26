package services

import (
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
)

var transactionalEmailKinds = []string{
	models.EmailKindPasswordReset,
	models.EmailKindEmailVerification,
	models.EmailKindAccountApproved,
	models.EmailKindUserInvited,
	models.EmailKindSiteAccessGranted,
}

func TestEmailStringsCoverDashboardLocales(t *testing.T) {
	for _, locale := range DashboardLocales {
		for _, kind := range transactionalEmailKinds {
			text, ok := emailStrings[locale][kind]
			if !ok {
				t.Fatalf("email strings for %q have no %q", locale, kind)
			}
			if text.Subject == "" || text.Heading == "" || text.Intro == "" || text.Button == "" || strings.Count(text.Greeting, "%s") != 1 {
				t.Fatalf("email strings for %q/%q are incomplete: %+v", locale, kind, text)
			}
		}
	}
}

func TestRenderTransactionalEmailFallsBackAndEscapes(t *testing.T) {
	subject, html, err := renderTransactionalEmail(models.EmailKindPasswordReset, "xx", "<b>Ada</b>", "", "https://cms.example/reset?token=a&b=c")
	if err != nil {
		t.Fatal(err)
	}
	if subject != emailStrings[models.DefaultLocaleCode][models.EmailKindPasswordReset].Subject {
		t.Fatalf("unknown locale did not fall back to the default copy: %q", subject)
	}
	if !strings.Contains(html, `<html lang="en">`) {
		t.Fatalf("fallback email is not marked with the default language:\n%s", html)
	}
	if strings.Contains(html, "<b>Ada</b>") || !strings.Contains(html, "&lt;b&gt;Ada&lt;/b&gt;") {
		t.Fatalf("recipient name was not escaped:\n%s", html)
	}
	if !strings.Contains(html, "background-color: #007bff") {
		t.Fatalf("button color missing:\n%s", html)
	}
	if _, _, err := renderTransactionalEmail("unknown", "en", "Ada", "", "https://cms.example"); err == nil {
		t.Fatal("unknown kind rendered without error")
	}
}

func TestRenderTransactionalEmailNamesPlace(t *testing.T) {
	for _, kind := range []string{models.EmailKindUserInvited, models.EmailKindSiteAccessGranted} {
		subject, html, err := renderTransactionalEmail(kind, "en", "Ada", "Tom & Co\n News", "https://cms.example")
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(subject, "Tom & Co News") || strings.Contains(subject+html, emailPlace) {
			t.Fatalf("%s subject does not name the place on one line: %q", kind, subject)
		}
		if strings.Count(html, "Tom &amp; Co News") != 2 {
			t.Fatalf("%s body does not name the escaped place in its heading and intro:\n%s", kind, html)
		}
	}
}
