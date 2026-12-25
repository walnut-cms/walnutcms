package integration

import (
	"net/http"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestFormResponseReadState(t *testing.T) {
	env, fixtures := setupSeed(t)
	formPath := "/api/admin/site-1/forms/" + fixtures.Form.ID.String()

	responses := make([]models.FormResponse, 3)
	for i := range responses {
		responses[i] = models.FormResponse{
			FormID:      fixtures.Form.ID,
			SiteID:      "site-1",
			Payload:     models.JSONMap{"name": "Ada"},
			SubmittedAt: time.Now().Add(time.Duration(-i) * time.Minute),
		}
		if err := env.DB.Create(&responses[i]).Error; err != nil {
			t.Fatalf("create response: %v", err)
		}
	}

	unreadCount := func() int64 {
		t.Helper()
		rr := env.Request(t, http.MethodGet, formPath, nil, &fixtures.Viewer)
		if rr.Code != http.StatusOK {
			t.Fatalf("get form: %d %s", rr.Code, rr.Body.String())
		}
		var form struct {
			UnreadCount int64 `json:"unread_count"`
		}
		testsupport.DecodeJSON(t, rr, &form)
		return form.UnreadCount
	}
	listIDs := func(status string) []string {
		t.Helper()
		rr := env.Request(t, http.MethodGet, formPath+"/responses?status="+status, nil, &fixtures.Viewer)
		if rr.Code != http.StatusOK {
			t.Fatalf("list %s responses: %d %s", status, rr.Code, rr.Body.String())
		}
		var items []struct {
			ID string `json:"id"`
		}
		testsupport.DecodeJSON(t, rr, &items)
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.ID
		}
		return ids
	}
	setRead := func(body map[string]any) int64 {
		t.Helper()
		// Viewers can change read state: opening a response marks it read.
		rr := env.Request(t, http.MethodPut, formPath+"/responses/read", body, &fixtures.Viewer)
		if rr.Code != http.StatusOK {
			t.Fatalf("set read: %d %s", rr.Code, rr.Body.String())
		}
		var result struct {
			Updated int64 `json:"updated"`
		}
		testsupport.DecodeJSON(t, rr, &result)
		return result.Updated
	}

	if got := unreadCount(); got != 3 {
		t.Fatalf("expected 3 unread responses, got %d", got)
	}

	first := responses[0].ID.String()
	if updated := setRead(map[string]any{"ids": []string{first}, "read": true}); updated != 1 {
		t.Fatalf("expected 1 response marked read, got %d", updated)
	}
	var stored models.FormResponse
	if err := env.DB.First(&stored, "id = ?", first).Error; err != nil {
		t.Fatalf("load response: %v", err)
	}
	if stored.ReadAt == nil {
		t.Fatal("expected read_at to be set")
	}
	firstReadAt := *stored.ReadAt

	// Marking it read again keeps the time it was first read.
	if updated := setRead(map[string]any{"ids": []string{first}, "read": true}); updated != 0 {
		t.Fatalf("expected an already read response to stay unchanged, got %d", updated)
	}
	if err := env.DB.First(&stored, "id = ?", first).Error; err != nil {
		t.Fatalf("reload response: %v", err)
	}
	if stored.ReadAt == nil || !stored.ReadAt.Equal(firstReadAt) {
		t.Fatalf("expected first read time %v to be kept, got %v", firstReadAt, stored.ReadAt)
	}

	if got := listIDs("read"); len(got) != 1 || got[0] != first {
		t.Fatalf("expected only %s to be read, got %v", first, got)
	}
	if got := listIDs("unread"); len(got) != 2 {
		t.Fatalf("expected 2 unread responses, got %v", got)
	}
	if got := unreadCount(); got != 2 {
		t.Fatalf("expected 2 unread responses, got %d", got)
	}

	if updated := setRead(map[string]any{"all": true, "read": true}); updated != 2 {
		t.Fatalf("expected mark all read to update 2 responses, got %d", updated)
	}
	if got := unreadCount(); got != 0 {
		t.Fatalf("expected no unread responses, got %d", got)
	}

	if updated := setRead(map[string]any{"ids": []string{first}, "read": false}); updated != 1 {
		t.Fatalf("expected 1 response marked unread, got %d", updated)
	}
	if got := listIDs("unread"); len(got) != 1 || got[0] != first {
		t.Fatalf("expected only %s to be unread, got %v", first, got)
	}

	if rr := env.Request(t, http.MethodGet, formPath+"/responses?status=spam", nil, &fixtures.Viewer); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected unknown status to be rejected, got %d", rr.Code)
	}
	if rr := env.Request(t, http.MethodPut, formPath+"/responses/read", map[string]any{"read": true}, &fixtures.Viewer); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected a request without ids or all to be rejected, got %d", rr.Code)
	}
	// Leaving out read must not be taken as "mark unread".
	if rr := env.Request(t, http.MethodPut, formPath+"/responses/read", map[string]any{"all": true}, &fixtures.Viewer); rr.Code != http.StatusBadRequest {
		t.Fatalf("expected a request without read to be rejected, got %d", rr.Code)
	}
	if got := listIDs("unread"); len(got) != 1 || got[0] != first {
		t.Fatalf("a rejected request changed read state: unread = %v", got)
	}
}
