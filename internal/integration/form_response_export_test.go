package integration

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// seedSignupForm creates a form with a newsletter box and a plan dropdown, and
// one response per entry, the first entry being the newest.
func seedSignupForm(t *testing.T, env *testsupport.TestEnv, responses []models.FormResponse) (models.Form, string) {
	t.Helper()
	form := models.Form{
		ID: uuid.New(), SiteID: "site-1", Name: "Signup", Slug: "signup", IsActive: true,
		Schema: models.JSONMap{"fields": []any{
			map[string]any{"key": "name", "label": "Name", "type": "text", "required": true},
			map[string]any{"key": "email", "label": "Email", "type": "email"},
			map[string]any{"key": "phone", "label": "Phone", "type": "phone"},
			map[string]any{"key": "seats", "label": "Seats", "type": "number"},
			map[string]any{"key": "plan", "label": "Plan", "type": "select", "options": []any{
				map[string]any{"label": "Basic plan", "value": "basic"},
				map[string]any{"label": "Pro, yearly", "value": "pro"},
				map[string]any{"label": "Team", "value": "team"},
			}},
			map[string]any{"key": "newsletter", "label": "Newsletter", "type": "checkbox"},
		}},
	}
	if err := env.DB.Create(&form).Error; err != nil {
		t.Fatal(err)
	}
	newest := time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)
	for i := range responses {
		responses[i].FormID, responses[i].SiteID = form.ID, form.SiteID
		responses[i].SubmittedAt = newest.Add(time.Duration(-i) * time.Hour)
	}
	if err := env.DB.CreateInBatches(&responses, 200).Error; err != nil {
		t.Fatal(err)
	}
	return form, "/api/admin/site-1/forms/" + form.ID.String() + "/responses"
}

func signupResponses() []models.FormResponse {
	french := "fr"
	read := time.Now()
	return []models.FormResponse{
		{Payload: models.JSONMap{"name": "Ada", "email": "ada@example.com", "phone": "+44 20 7946 0000", "seats": -2.5, "plan": "basic", "newsletter": true}},
		{Payload: models.JSONMap{"name": "Bo", "email": "bo@example.com", "plan": "pro", "newsletter": false}, LocaleCode: &french},
		// The frontend sent nothing for the unticked box.
		{Payload: models.JSONMap{"name": "Cy", "email": "cy@example.com", "plan": "team"}},
		{Payload: models.JSONMap{"name": "Di, \"D\"", "email": "di@example.com", "plan": "pro", "newsletter": true}, ReadAt: &read},
		{Payload: models.JSONMap{"name": "Bot", "email": "bot@example.com", "plan": "pro", "newsletter": true}, IsSpam: true},
		{Payload: models.JSONMap{"name": "=HYPERLINK(\"http://evil.example\")", "email": "+eve@example.com"}},
	}
}

func readExport(t *testing.T, body string) [][]string {
	t.Helper()
	body, ok := strings.CutPrefix(body, "\uFEFF")
	if !ok {
		t.Fatalf("expected a byte order mark so Excel reads UTF-8, got %q", body)
	}
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil {
		t.Fatalf("parse export: %v\n%s", err, body)
	}
	return rows
}

func TestFormResponseAnswerFilters(t *testing.T) {
	env, fixtures := setupSeed(t)
	_, path := seedSignupForm(t, env, signupResponses())
	eve := "=HYPERLINK(\"http://evil.example\")"

	for _, test := range []struct {
		query string
		names []string
	}{
		{"", []string{"Ada", "Bo", "Cy", "Di, \"D\"", "Bot", eve}},
		{"filter[newsletter]=true", []string{"Ada", "Di, \"D\"", "Bot"}},
		{"filter[newsletter]=false", []string{"Bo", "Cy", eve}},
		{"filter[plan]=pro", []string{"Bo", "Di, \"D\"", "Bot"}},
		{"filter[plan]=basic&filter[plan]=team", []string{"Ada", "Cy"}},
		{"filter[plan]=pro&filter[newsletter]=true", []string{"Di, \"D\"", "Bot"}},
		{"filter[plan]=pro&filter[newsletter]=true&spam=false", []string{"Di, \"D\""}},
		{"filter[newsletter]=true&spam=true", []string{"Bot"}},
		{"filter[newsletter]=true&status=unread&search=ada", []string{"Ada"}},
		{"filter[plan]=pro&locale=fr", []string{"Bo"}},
		// An option removed from the form still finds its old answers.
		{"filter[plan]=retired", nil},
	} {
		query, err := url.ParseQuery(test.query)
		if err != nil {
			t.Fatal(err)
		}
		rr := env.Request(t, http.MethodGet, path+"?"+query.Encode(), nil, &fixtures.Viewer)
		if rr.Code != http.StatusOK {
			t.Fatalf("%q: %d %s", test.query, rr.Code, rr.Body.String())
		}
		var items []models.FormResponse
		testsupport.DecodeJSON(t, rr, &items)
		var names []string
		for _, item := range items {
			names = append(names, item.Payload["name"].(string))
		}
		if !slices.Equal(names, test.names) {
			t.Errorf("%q: got %q, want %q", test.query, names, test.names)
		}
	}

	// Ignoring a filter would show, and export, people who did not match it.
	for _, query := range []string{
		"filter[gone]=true", "filter[email]=ada@example.com", "filter[newsletter]=yes",
		"filter[newsletter]=true&filter[newsletter]=false", "status=spam",
	} {
		values, err := url.ParseQuery(query)
		if err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{path, path + "/export"} {
			if rr := env.Request(t, http.MethodGet, target+"?"+values.Encode(), nil, &fixtures.Editor); rr.Code != http.StatusBadRequest {
				t.Errorf("%s?%s: expected 400, got %d", target, query, rr.Code)
			}
		}
	}
}

func TestFormResponseExport(t *testing.T) {
	env, fixtures := setupSeed(t)
	form, path := seedSignupForm(t, env, signupResponses())
	path += "/export"

	export := func(query url.Values) [][]string {
		t.Helper()
		rr := env.Request(t, http.MethodGet, path+"?"+query.Encode(), nil, &fixtures.Editor)
		if rr.Code != http.StatusOK {
			t.Fatalf("export: %d %s", rr.Code, rr.Body.String())
		}
		if got := rr.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
			t.Fatalf("content type = %q", got)
		}
		return readExport(t, rr.Body.String())
	}

	// Columns keep the form's order, whatever order they were asked for in.
	got := export(url.Values{"filter[newsletter]": {"true"}, "fields": {"email,name"}})
	want := [][]string{{"Name", "Email"}, {"Ada", "ada@example.com"}, {"Di, \"D\"", "di@example.com"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("newsletter export:\n got %q\nwant %q", got, want)
	}

	got = export(url.Values{"include": {"submitted_at,locale"}})
	want = [][]string{
		{"Submitted (UTC)", "Language", "Name", "Email", "Phone", "Seats", "Plan", "Newsletter"},
		{"2026-05-04 12:00:00", "", "Ada", "ada@example.com", "+44 20 7946 0000", "-2.5", "Basic plan", "Yes"},
		{"2026-05-04 11:00:00", "fr", "Bo", "bo@example.com", "", "", "Pro, yearly", "No"},
		{"2026-05-04 10:00:00", "", "Cy", "cy@example.com", "", "", "Team", ""},
		{"2026-05-04 09:00:00", "", "Di, \"D\"", "di@example.com", "", "", "Pro, yearly", "Yes"},
		{"2026-05-04 07:00:00", "", "'=HYPERLINK(\"http://evil.example\")", "'+eve@example.com", "", "", "", ""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("full export:\n got %q\nwant %q", got, want)
	}

	// Asking for spam does not bring it back.
	if got = export(url.Values{"spam": {"true"}, "fields": {"name"}}); len(got) != 6 {
		t.Fatalf("expected the five real responses, got %q", got)
	}
	if got = export(url.Values{"search": {"nobody"}, "fields": {"name"}}); len(got) != 1 {
		t.Fatalf("expected only the headings, got %q", got)
	}

	for _, query := range []string{"fields=gone", "include=ip"} {
		if rr := env.Request(t, http.MethodGet, path+"?"+query, nil, &fixtures.Editor); rr.Code != http.StatusBadRequest {
			t.Errorf("%s: expected 400, got %d", query, rr.Code)
		}
	}
	for _, user := range []*models.User{&fixtures.Viewer, &fixtures.Author} {
		if rr := env.Request(t, http.MethodGet, path, nil, user); rr.Code != http.StatusForbidden {
			t.Errorf("%s: expected 403, got %d", user.Email, rr.Code)
		}
	}

	logs, total, err := services.NewAuditService().GetLogsFiltered(services.AuditLogFilters{
		SiteID: "site-1", Action: models.AuditActionExportResponses, Limit: 10,
	})
	if err != nil || total != 4 {
		t.Fatalf("expected one audit event per download, got %d: %v", total, err)
	}
	first := logs[len(logs)-1]
	values, _ := first.NewValues.Data.(map[string]any)
	if first.EntityType != "form" || first.EntityID != form.ID.String() || values["name"] != "Signup" ||
		!reflect.DeepEqual(values["columns"], []any{"Name", "Email"}) {
		t.Fatalf("audit event = %+v", first)
	}
}

func TestFormResponseExportCoversEveryBatch(t *testing.T) {
	env, fixtures := setupSeed(t)
	responses := make([]models.FormResponse, 250)
	for i := range responses {
		responses[i].Payload = models.JSONMap{"name": fmt.Sprintf("Person %d", i)}
	}
	form, path := seedSignupForm(t, env, responses)
	// Responses that arrived together must not be skipped between batches.
	if err := env.DB.Model(&models.FormResponse{}).Where("form_id = ?", form.ID).
		Update("submitted_at", time.Date(2026, 5, 4, 12, 0, 0, 0, time.UTC)).Error; err != nil {
		t.Fatal(err)
	}

	rr := env.Request(t, http.MethodGet, path+"/export?fields=name", nil, &fixtures.Editor)
	if rr.Code != http.StatusOK {
		t.Fatalf("export: %d %s", rr.Code, rr.Body.String())
	}
	seen := map[string]bool{}
	for _, row := range readExport(t, rr.Body.String())[1:] {
		if seen[row[0]] {
			t.Fatalf("%s was exported twice", row[0])
		}
		seen[row[0]] = true
	}
	if len(seen) != len(responses) {
		t.Fatalf("exported %d of %d responses", len(seen), len(responses))
	}
}
