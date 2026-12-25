package testsupport

import (
	"net/http/httptest"
	"testing"
)

func TestOpenAPIResponseValidation(t *testing.T) {
	OpenAPIContract(t)
	for _, tc := range []struct {
		name, method, path, media, body string
		status                          int
		wantError                       bool
	}{
		{"typed payload", "GET", "/api/admin/site-1/assets/stats", "application/json", `{"data":{"total":0,"total_bytes":0,"types":{"image":0,"document":0},"folders":[]}}`, 200, false},
		{"wrong payload type", "GET", "/api/admin/site-1/assets/stats", "application/json", `{"data":{"total":"zero","total_bytes":0,"types":{"image":0,"document":0},"folders":[]}}`, 200, true},
		{"missing envelope", "GET", "/api/admin/site-1/assets/stats", "application/json", `{}`, 200, true},
		{"wrong success status", "POST", "/api/admin/site-1/assets", "application/json", `{}`, 200, true},
		{"wrong media type", "GET", "/api/admin/site-1/assets/stats", "text/plain", `OK`, 200, true},
		{"empty deletion", "DELETE", "/api/admin/site-1/assets/asset-id", "", "", 204, false},
		{"nonempty deletion", "DELETE", "/api/admin/site-1/assets/asset-id", "application/json", `{}`, 204, true},
		{"binary download", "GET", "/api/plugin/v1/jobs/job-id/file", "application/octet-stream", "source", 200, false},
		{"default error", "GET", "/api/admin/site-1/assets", "application/json", `{"error":{"code":"internal_error","message":"Unavailable"}}`, 500, false},
		{"wrong error", "GET", "/api/admin/site-1/assets", "application/json", `{"message":"Unavailable"}`, 500, true},
		{"uncontracted route", "GET", "/not-a-route", "text/plain", "not found", 404, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			rr := httptest.NewRecorder()
			if tc.media != "" {
				rr.Header().Set("Content-Type", tc.media)
			}
			rr.WriteHeader(tc.status)
			rr.WriteString(tc.body)
			err := validateOpenAPIResponse(req, rr)
			if (err != nil) != tc.wantError {
				t.Fatalf("validation error = %v, want error = %v", err, tc.wantError)
			}
		})
	}
}
