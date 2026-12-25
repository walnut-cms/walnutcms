package integration

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestAssetFoldersCRUDAndMove(t *testing.T) {
	env, fixtures := setupSeed(t)

	create := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{
		"name": "Marketing",
	}, &fixtures.Editor)
	if create.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating folder, got %d: %s", create.Code, create.Body.String())
	}

	var created struct {
		Data struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, create, &created)
	if created.Data.ID == "" || created.Data.Name != "Marketing" {
		t.Fatalf("unexpected folder response: %s", create.Body.String())
	}
	parentID := created.Data.ID

	child := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{
		"name":      "Hero images",
		"parent_id": parentID,
	}, &fixtures.Editor)
	if child.Code != http.StatusCreated {
		t.Fatalf("expected 201 creating child folder, got %d: %s", child.Code, child.Body.String())
	}
	var childCreated struct {
		Data struct {
			ID       string `json:"id"`
			ParentID string `json:"parent_id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, child, &childCreated)
	if childCreated.Data.ParentID != parentID {
		t.Fatalf("expected child parent_id %s, got %s", parentID, childCreated.Data.ParentID)
	}

	list := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/folders", nil, &fixtures.Editor)
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "Marketing") || !strings.Contains(list.Body.String(), "Hero images") {
		t.Fatalf("expected both folders in list, got %d: %s", list.Code, list.Body.String())
	}

	move := env.Request(t, http.MethodPut, "/api/admin/site-1/assets/"+fixtures.Asset.ID.String()+"/folder", map[string]interface{}{
		"folder_id": parentID,
	}, &fixtures.Editor)
	if move.Code != http.StatusOK {
		t.Fatalf("expected 200 moving asset, got %d: %s", move.Code, move.Body.String())
	}

	inFolder := env.Request(t, http.MethodGet, "/api/admin/site-1/assets?folder_id="+parentID, nil, &fixtures.Editor)
	if inFolder.Code != http.StatusOK || !strings.Contains(inFolder.Body.String(), fixtures.Asset.ID.String()) {
		t.Fatalf("expected asset in folder listing, got %d: %s", inFolder.Code, inFolder.Body.String())
	}

	atRoot := env.Request(t, http.MethodGet, "/api/admin/site-1/assets?folder_id=root", nil, &fixtures.Editor)
	if atRoot.Code != http.StatusOK || strings.Contains(atRoot.Body.String(), fixtures.Asset.ID.String()) {
		t.Fatalf("expected asset absent from root listing, got %d: %s", atRoot.Code, atRoot.Body.String())
	}

	// Deleting the (top-level) parent reparents its contents up one level: the
	// child folder survives as a root folder, and the asset moves to the root.
	// Folder deletion requires assets:delete, which editors lack — so delete as
	// an admin.
	del := env.Request(t, http.MethodDelete, "/api/admin/site-1/assets/folders/"+parentID, nil, &fixtures.Admin)
	if del.Code != http.StatusNoContent {
		t.Fatalf("expected 204 deleting folder, got %d: %s", del.Code, del.Body.String())
	}

	afterDelete := env.Request(t, http.MethodGet, "/api/admin/site-1/assets/folders", nil, &fixtures.Editor)
	if strings.Contains(afterDelete.Body.String(), "Marketing") {
		t.Fatalf("expected deleted parent folder absent: %s", afterDelete.Body.String())
	}
	if !strings.Contains(afterDelete.Body.String(), "Hero images") {
		t.Fatalf("expected child folder reparented (still present) after parent delete: %s", afterDelete.Body.String())
	}

	var childAfter struct {
		Data []struct {
			Name     string  `json:"name"`
			ParentID *string `json:"parent_id"`
		} `json:"data"`
	}
	testsupport.DecodeJSON(t, afterDelete, &childAfter)
	for _, f := range childAfter.Data {
		if f.Name == "Hero images" && f.ParentID != nil {
			t.Fatalf("expected child reparented to root (nil parent), got parent %v", *f.ParentID)
		}
	}

	backAtRoot := env.Request(t, http.MethodGet, "/api/admin/site-1/assets?folder_id=root", nil, &fixtures.Editor)
	if !strings.Contains(backAtRoot.Body.String(), fixtures.Asset.ID.String()) {
		t.Fatalf("expected asset back at root after folder delete, got: %s", backAtRoot.Body.String())
	}
}

func TestAssetFolderParentValidation(t *testing.T) {
	env, fixtures := setupSeed(t)
	foreign := models.AssetFolder{SiteID: fixtures.SecondarySite.ID, Name: "Other site folder"}
	if err := env.DB.Create(&foreign).Error; err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{"bad-uuid", uuid.NewString(), foreign.ID.String()} {
		response := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{"name": "Rejected", "parent_id": parent}, &fixtures.Editor)
		if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), `"code":"invalid_parent"`) {
			t.Fatalf("invalid parent %q: %d %s", parent, response.Code, response.Body.String())
		}
	}
	// Fail only the parent lookup, leaving authentication and site queries active.
	const callback = "test:folder_parent_failure"
	if err := env.DB.Callback().Query().Before("gorm:query").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "asset_folders" {
			tx.AddError(errors.New("parent lookup unavailable"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { env.DB.Callback().Query().Remove(callback) })
	response := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]interface{}{"name": "Rejected", "parent_id": uuid.NewString()}, &fixtures.Editor)
	if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), `"code":"internal_error"`) {
		t.Fatalf("database failure: %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "parent lookup unavailable") {
		t.Fatal("database error leaked")
	}
}
