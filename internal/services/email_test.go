package services

import (
	"reflect"
	"strings"
	"testing"
	"time"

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
		labels := reflect.ValueOf(emailStrings[locale].Labels)
		for i := range labels.NumField() {
			if labels.Field(i).String() == "" {
				t.Fatalf("email strings for %q have no %s label", locale, labels.Type().Field(i).Name)
			}
		}
		for _, kind := range transactionalEmailKinds {
			text, ok := emailStrings[locale].Kinds[kind]
			if !ok {
				t.Fatalf("email strings for %q have no %q", locale, kind)
			}
			if text.Subject == "" || text.Heading == "" || text.Intro == "" || text.Button == "" {
				t.Fatalf("email strings for %q/%q are incomplete: %+v", locale, kind, text)
			}
		}
	}
}

func TestRenderTransactionalEmailFallsBackAndEscapes(t *testing.T) {
	subject, html, err := renderTransactionalEmail(transactionalEmail{
		Kind: models.EmailKindPasswordReset, Locale: "xx", Instance: "<b>Acme</b>", Account: "ada@example.com",
		URL: "https://cms.example/reset?token=a&b=c",
	})
	if err != nil {
		t.Fatal(err)
	}
	if subject != emailStrings[models.DefaultLocaleCode].Kinds[models.EmailKindPasswordReset].Subject {
		t.Fatalf("unknown locale did not fall back to the default copy: %q", subject)
	}
	if !strings.Contains(html, `<html lang="en">`) {
		t.Fatalf("fallback email is not marked with the default language:\n%s", html)
	}
	if strings.Contains(html, "<b>Acme</b>") || !strings.Contains(html, "&lt;b&gt;Acme&lt;/b&gt;") {
		t.Fatalf("instance name was not escaped:\n%s", html)
	}
	if strings.Count(html, "https://cms.example/reset?token=a&amp;b=c") != 3 {
		t.Fatalf("expected the link on the button and written out below it:\n%s", html)
	}
	if strings.Count(html, "<!--[if mso]>") != 2 {
		t.Fatalf("Outlook-only markup was stripped:\n%s", html)
	}
	if _, _, err := renderTransactionalEmail(transactionalEmail{Kind: "unknown", Locale: "en"}); err == nil {
		t.Fatal("unknown kind rendered without error")
	}
}

func TestRenderTransactionalEmailNamesPlace(t *testing.T) {
	for _, kind := range []string{models.EmailKindUserInvited, models.EmailKindSiteAccessGranted} {
		for _, email := range []transactionalEmail{
			{Kind: kind, Locale: "en", Instance: "Acme", Site: "Tom & Co\n News"},
			{Kind: kind, Locale: "en", Instance: "Tom & Co\n News"},
		} {
			subject, html, err := renderTransactionalEmail(email)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(subject, "Tom & Co News") || strings.Contains(subject+html, emailPlace) {
				t.Fatalf("%s subject does not name the place on one line: %q", kind, subject)
			}
			if !strings.Contains(html, "Tom &amp; Co News</h1>") {
				t.Fatalf("%s heading does not name the escaped place:\n%s", kind, html)
			}
		}
	}
}

func TestTransactionalEmailShowsOnlyRowsThatApply(t *testing.T) {
	labels := emailStrings[models.DefaultLocaleCode].Labels
	requested := time.Date(2026, 12, 26, 23, 10, 0, 0, time.FixedZone("IST", 5*3600+1800))
	account := emailRow{"Account", "ada@example.com"}

	for name, test := range map[string]struct {
		email transactionalEmail
		want  []emailRow
	}{
		"notice": {transactionalEmail{Account: "ada@example.com"}, []emailRow{account}},
		"site notice": {
			transactionalEmail{Account: "ada@example.com", Site: "News"},
			[]emailRow{account, {"Site", "News"}},
		},
		"requested link": {
			transactionalEmail{Account: "ada@example.com", RequestedAt: requested, LinkExpiresAt: requested.Add(time.Hour)},
			[]emailRow{
				account, {"Requested", "26 Dec 2026, 17:40 UTC"},
				{"Link expires", "26 Dec 2026, 18:40 UTC"}, {"Can be used", "Once"},
			},
		},
	} {
		if got := test.email.rows(labels); !reflect.DeepEqual(got, test.want) {
			t.Errorf("%s: got rows %v, want %v", name, got, test.want)
		}
	}
}
