package integration

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestPublicFormSubmissionSuccessSpamAndMetaCapture(t *testing.T) {
	env, _ := setupSeed(t)

	body := strings.NewReader(`{"name":"Ada","email":"ada@example.com","website":"https://spam.example.com"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/form/contact", body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "203.0.113.10")
	req.Header.Set("User-Agent", "integration-test")
	req.Header.Set("Origin", "https://example.com")

	rr := httptest.NewRecorder()
	env.Router.ServeHTTP(rr, req)
	testsupport.AssertOpenAPIResponse(t, req, rr)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}

	var submitted struct {
		ID string `json:"id"`
	}
	testsupport.DecodeJSON(t, rr, &submitted)

	var response models.FormResponse
	if err := env.DB.First(&response, "id = ?", submitted.ID).Error; err != nil {
		t.Fatalf("load form response: %v", err)
	}
	if !response.IsSpam {
		t.Fatalf("expected honeypot submission to be flagged as spam")
	}
	if _, exists := response.Payload["website"]; exists {
		t.Fatalf("expected honeypot field to be removed from payload")
	}
	if response.Meta["ip"] != "192.0.2.1" {
		t.Fatalf("expected spoofed forwarded ip to be ignored, got %+v", response.Meta)
	}

	legitimate := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", map[string]interface{}{
		"name":    "Grace",
		"email":   "grace@example.com",
		"website": "",
	}, nil)
	if legitimate.Code != http.StatusCreated {
		t.Fatalf("expected empty honeypot submission to succeed, got %d: %s", legitimate.Code, legitimate.Body.String())
	}
	testsupport.DecodeJSON(t, legitimate, &submitted)
	response = models.FormResponse{}
	if err := env.DB.First(&response, "id = ?", submitted.ID).Error; err != nil {
		t.Fatalf("load legitimate form response: %v", err)
	}
	if response.IsSpam {
		t.Fatal("expected empty honeypot submission not to be flagged as spam")
	}
	if _, exists := response.Payload["website"]; exists {
		t.Fatal("expected empty honeypot field to be removed from payload")
	}
}

func TestPublicFormSubmissionValidationErrors(t *testing.T) {
	env, fixtures := setupSeed(t)

	fixtures.Form.IsActive = false
	if err := env.DB.Save(&fixtures.Form).Error; err != nil {
		t.Fatalf("deactivate form: %v", err)
	}

	inactive := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", map[string]string{
		"name": "Ada",
	}, nil)
	if inactive.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", inactive.Code, inactive.Body.String())
	}

	if err := env.DB.Model(&fixtures.Form).Update("is_active", true).Error; err != nil {
		t.Fatalf("reactivate form: %v", err)
	}

	invalidReq := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/form/contact", strings.NewReader(`{"bad"`))
	invalidReq.Header.Set("Content-Type", "application/json")
	invalidRes := httptest.NewRecorder()
	env.Router.ServeHTTP(invalidRes, invalidReq)
	if invalidRes.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", invalidRes.Code, invalidRes.Body.String())
	}

	oversizedReq := httptest.NewRequest(http.MethodPost, "/api/v1/site-1/form/contact", strings.NewReader(`{"payload":"`+strings.Repeat("a", 1024*1024)+`"}`))
	oversizedReq.Header.Set("Content-Type", "application/json")
	oversizedRes := httptest.NewRecorder()
	env.Router.ServeHTTP(oversizedRes, oversizedReq)
	if oversizedRes.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413, got %d: %s", oversizedRes.Code, oversizedRes.Body.String())
	}
}

func TestPublicFormSubmissionSchemaValidation(t *testing.T) {
	env, fixtures := setupSeed(t)

	// The seeded contact form declares: name (text, required),
	// email (email, required), message (textarea, optional).
	cases := []struct {
		name    string
		payload map[string]interface{}
		wantMsg string
	}{
		{"unknown key", map[string]interface{}{"name": "Ada", "email": "ada@example.com", "extra": "x"}, "unknown field"},
		{"missing required", map[string]interface{}{"name": "Ada"}, "missing required field"},
		{"empty required string", map[string]interface{}{"name": "  ", "email": "ada@example.com"}, "missing required field"},
		{"bad email", map[string]interface{}{"name": "Ada", "email": "not-an-email"}, "valid email"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", tc.payload, nil)
			if res.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422, got %d: %s", res.Code, res.Body.String())
			}
			if !strings.Contains(res.Body.String(), tc.wantMsg) {
				t.Fatalf("expected error containing %q, got %s", tc.wantMsg, res.Body.String())
			}
		})
	}

	valid := env.Request(t, http.MethodPost, "/api/v1/site-1/form/contact", map[string]interface{}{
		"name":    "Ada",
		"email":   "ada@example.com",
		"message": "Hello there",
	}, nil)
	if valid.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", valid.Code, valid.Body.String())
	}

	createForm := env.Request(t, http.MethodPost, "/api/admin/site-1/forms", map[string]interface{}{
		"name": "RSVP",
		"slug": "rsvp",
		"schema": map[string]interface{}{"fields": []interface{}{
			map[string]interface{}{"key": "phone", "label": "Phone", "type": "phone"},
			map[string]interface{}{"key": "guests", "label": "Guests", "type": "number"},
			map[string]interface{}{"key": "meal", "label": "Meal", "type": "select", "options": []interface{}{
				map[string]interface{}{"label": "Veg", "value": "veg"},
				map[string]interface{}{"label": "Non-veg", "value": "nonveg"},
			}},
			map[string]interface{}{"key": "consent", "label": "I agree", "type": "checkbox", "required": true},
			map[string]interface{}{"key": "visit_date", "label": "Date", "type": "date"},
		}},
	}, &fixtures.Editor)
	if createForm.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating rsvp form, got %d: %s", createForm.Code, createForm.Body.String())
	}

	typeCases := []struct {
		name    string
		payload map[string]interface{}
		wantMsg string
	}{
		{"bad phone", map[string]interface{}{"phone": "call me maybe", "consent": true}, "valid phone number"},
		{"bad number", map[string]interface{}{"guests": "many", "consent": true}, "must be a number"},
		{"invalid select option", map[string]interface{}{"meal": "steak", "consent": true}, "allowed options"},
		{"required checkbox false", map[string]interface{}{"consent": false}, "must be checked"},
		{"checkbox as string", map[string]interface{}{"consent": "true"}, "true or false"},
		{"bad date", map[string]interface{}{"visit_date": "15/07/2026", "consent": true}, "YYYY-MM-DD"},
	}
	for _, tc := range typeCases {
		t.Run(tc.name, func(t *testing.T) {
			res := env.Request(t, http.MethodPost, "/api/v1/site-1/form/rsvp", tc.payload, nil)
			if res.Code != http.StatusUnprocessableEntity {
				t.Fatalf("expected 422, got %d: %s", res.Code, res.Body.String())
			}
			if !strings.Contains(res.Body.String(), tc.wantMsg) {
				t.Fatalf("expected error containing %q, got %s", tc.wantMsg, res.Body.String())
			}
		})
	}

	validRSVP := env.Request(t, http.MethodPost, "/api/v1/site-1/form/rsvp", map[string]interface{}{
		"phone":      "+1 (555) 123-4567",
		"guests":     "3",
		"meal":       "veg",
		"consent":    true,
		"visit_date": "2026-08-01",
	}, nil)
	if validRSVP.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", validRSVP.Code, validRSVP.Body.String())
	}

	var rsvpResponse models.FormResponse
	if err := env.DB.Order("submitted_at DESC").First(&rsvpResponse, "site_id = ?", "site-1").Error; err != nil {
		t.Fatalf("load rsvp response: %v", err)
	}
	if guests, ok := rsvpResponse.Payload["guests"].(float64); !ok || guests != 3 {
		t.Fatalf("expected numeric string to be normalized to a number, got %T %v", rsvpResponse.Payload["guests"], rsvpResponse.Payload["guests"])
	}
}
