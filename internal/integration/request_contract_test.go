package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/plugins"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestListLimitsMatchResponseMetadata(t *testing.T) {
	env, fixtures := setupSeed(t)
	repository := models.BackupRepository{Provider: "s3", Bucket: "test", Endpoint: "https://s3.example.com", Prefix: "backups",
		AccessKeyEncrypted: "access", SecretKeyEncrypted: "secret"}
	if err := env.DB.Create(&repository).Error; err != nil {
		t.Fatal(err)
	}
	for range 25 {
		run := models.BackupRun{TriggerSource: models.BackupTriggerManual, Status: models.BackupStatusPending,
			PluginID: plugins.BackupPluginID, RepositoryID: repository.ID}
		if err := env.DB.Create(&run).Error; err != nil {
			t.Fatal(err)
		}
		if err := env.DB.Create(&models.RestoreRun{BackupRunID: run.ID, Status: models.RestoreStatusPending}).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		path          string
		limit, length int
	}{
		{"/api/admin/backups?limit=99999", 20, 20},
		{"/api/admin/backups/restores?limit=99999", 20, 20},
		{"/api/admin/backups?limit=0", 20, 20},
		{"/api/admin/backups?limit=100", 100, 25},
		{"/api/admin/site-1/content/article?limit=99999", 20, -1},
		{"/api/admin/site-1/archive?limit=99999", 20, -1},
		{"/api/v1/site-1/content/article?limit=99999", 10, -1},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var r *httptest.ResponseRecorder
			if strings.HasPrefix(tc.path, "/api/v1/") {
				request := httptest.NewRequest(http.MethodGet, tc.path, nil)
				request.Header.Set("Authorization", "Bearer "+fixtures.APIKeySecret)
				r = httptest.NewRecorder()
				env.Router.ServeHTTP(r, request)
				testsupport.AssertOpenAPIResponse(t, request, r)
			} else {
				r = env.Request(t, http.MethodGet, tc.path, nil, &fixtures.SuperAdmin)
			}
			if r.Code != 200 {
				t.Fatalf("%d: %s", r.Code, r.Body.String())
			}
			var body struct {
				Data []json.RawMessage `json:"data"`
				Meta struct {
					Limit   int  `json:"limit"`
					HasMore bool `json:"hasMore"`
				} `json:"meta"`
			}
			if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Meta.Limit != tc.limit || (tc.length >= 0 && len(body.Data) != tc.length) {
				t.Fatalf("incorrect page: %s", r.Body.String())
			}
			if tc.length == 20 && !body.Meta.HasMore {
				t.Fatal("next page hidden")
			}
		})
	}
}

func TestMalformedTransitionBodyCannotChangeWorkflow(t *testing.T) {
	env, fixtures := setupSeed(t)
	path := "/api/admin/site-1/content/article/" + fixtures.ArticleEntry.ID.String() + "/transitions/start_revision"
	for _, body := range []string{`{`, `{} {}`, `null`, `{"base_version_id":7}`} {
		r := env.Request(t, http.MethodPost, path, strings.NewReader(body), &fixtures.SuperAdmin)
		if r.Code != http.StatusBadRequest || !strings.Contains(r.Body.String(), `"code":"bad_request"`) {
			t.Fatalf("malformed body accepted: %d %s", r.Code, r.Body.String())
		}
	}
	var entry models.ContentEntry
	if err := env.DB.First(&entry, "id = ?", fixtures.ArticleEntry.ID).Error; err != nil {
		t.Fatal(err)
	}
	if entry.CurrentStageKey != fixtures.ArticleEntry.CurrentStageKey {
		t.Fatal("invalid request changed workflow")
	}
}
