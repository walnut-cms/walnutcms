package integration

import (
	"net/http"
	"strings"
	"testing"
)

func TestSystemUpdateStatusIsSuperAdminOnlyAndFailsClosedWithoutAgent(t *testing.T) {
	env, fixtures := setupSeed(t)

	denied := env.Request(t, http.MethodGet, "/api/admin/system/update", nil, &fixtures.Admin)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("expected admin update status to be forbidden, got %d: %s", denied.Code, denied.Body.String())
	}

	status := env.Request(t, http.MethodGet, "/api/admin/system/update", nil, &fixtures.SuperAdmin)
	if status.Code != http.StatusOK {
		t.Fatalf("expected super-admin update status, got %d: %s", status.Code, status.Body.String())
	}
	if !strings.Contains(status.Body.String(), `"supported":false`) || !strings.Contains(status.Body.String(), `"current_version":"dev"`) {
		t.Fatalf("expected a safe unavailable development status, got %s", status.Body.String())
	}
}
