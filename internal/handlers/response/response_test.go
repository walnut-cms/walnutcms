package response

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/apperror"
)

func TestServiceErrorClassifiesClientErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"invalid", apperror.Invalid("field title is required"), http.StatusBadRequest, "validation_error"},
		{"wrapped invalid", fmt.Errorf("save entry: %w", apperror.Invalid("field title is required")), http.StatusBadRequest, "validation_error"},
		{"forbidden", apperror.Forbidden("you do not have permission to run this transition"), http.StatusForbidden, "forbidden"},
		{"conflict", apperror.Conflict("upgrade to edit it"), http.StatusConflict, "conflict"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			ServiceError(recorder, httptest.NewRequest(http.MethodPost, "/", nil), tc.err, "Request failed")

			body := decodeError(t, recorder)
			if recorder.Code != tc.status || body.Error.Code != tc.code {
				t.Fatalf("got %d %q, want %d %q", recorder.Code, body.Error.Code, tc.status, tc.code)
			}
			appErr, _ := apperror.As(tc.err)
			if body.Error.Message != appErr.Error() {
				t.Fatalf("message = %q, want %q", body.Error.Message, appErr.Error())
			}
		})
	}
}

func TestServiceErrorHidesInternalDetails(t *testing.T) {
	internal := errors.New(`pq: duplicate key value violates unique constraint "users_email_key"`)
	recorder := httptest.NewRecorder()
	ServiceError(recorder, httptest.NewRequest(http.MethodGet, "/", nil), internal, "Failed to load content")

	body := decodeError(t, recorder)
	if recorder.Code != http.StatusInternalServerError || body.Error.Code != "internal_error" {
		t.Fatalf("got %d %q", recorder.Code, body.Error.Code)
	}
	if body.Error.Message != "Failed to load content" {
		t.Fatalf("message = %q", body.Error.Message)
	}
	if strings.Contains(recorder.Body.String(), "users_email_key") {
		t.Fatal("internal error detail leaked to the client")
	}
}

func decodeError(t *testing.T, recorder *httptest.ResponseRecorder) APIError {
	t.Helper()
	var body APIError
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}
