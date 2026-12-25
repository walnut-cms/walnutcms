package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/database"
)

func TestPermissionCacheFailsClosedWithoutDatabase(t *testing.T) {
	originalDB := database.DB
	defer func() {
		database.DB = originalDB
		InvalidatePermissionCache()
	}()
	database.DB = nil
	InvalidatePermissionCache()

	allowed, err := checkPermission(string(RoleAdmin), PermManageSettings)
	if err == nil {
		t.Fatal("expected permission backend error")
	}
	if allowed || HasPermission(string(RoleAdmin), PermManageSettings) {
		t.Fatal("permission cache granted access after a load failure")
	}
	if permCacheLoaded {
		t.Fatal("failed load was cached")
	}
	if !HasPermission(string(RoleSuperAdmin), PermManageSettings) {
		t.Fatal("super admin bypass should remain available")
	}
}

func TestRequirePermissionReturnsServiceUnavailableOnLoadFailure(t *testing.T) {
	originalDB := database.DB
	defer func() {
		database.DB = originalDB
		InvalidatePermissionCache()
	}()
	database.DB = nil
	InvalidatePermissionCache()

	nextCalled := false
	handler := RequirePermission(PermManageSettings)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		nextCalled = true
	}))
	request := httptest.NewRequest(http.MethodPut, "/api/admin/settings", nil)
	request = request.WithContext(context.WithValue(request.Context(), UserContextKey, &AuthUser{Role: string(RoleAdmin)}))
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusServiceUnavailable)
	}
	if nextCalled || !strings.Contains(recorder.Body.String(), "permission_backend_unavailable") {
		t.Fatalf("unexpected response: %s", recorder.Body.String())
	}
}
