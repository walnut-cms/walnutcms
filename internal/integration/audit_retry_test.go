package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/auditqueue"
	cmscrypto "github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"gorm.io/gorm"
)

func TestAuditFailureQueuesDetailedEventAndReplaysOnce(t *testing.T) {
	env, fixtures := setupSeed(t)
	directory := t.TempDir()
	configureAuditTestSpool(t, directory)
	if err := services.InitializeAuditSpool(); err != nil {
		t.Fatal(err)
	}
	failWrites := true
	attempts := 0
	const callback = "test:audit_unavailable"
	if err := env.DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_logs" && failWrites {
			attempts++
			tx.AddError(errors.New("synthetic audit storage outage"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Callback().Create().Remove(callback) })
	const privateName = "Private audit regression folder"
	response := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]string{"name": privateName}, &fixtures.Admin)
	if response.Code != http.StatusCreated {
		t.Fatalf("mutation failed during audit outage: %d %s", response.Code, response.Body.String())
	}
	if attempts != 1 {
		t.Fatalf("durably queued event should suppress generic fallback; got %d attempts", attempts)
	}
	queue := auditqueue.New(directory)
	entries, err := queue.Batch("", 100)
	if err != nil || len(entries) != 1 {
		t.Fatalf("detailed event was lost: %+v, %v", entries, err)
	}
	if bytes.Contains(entries[0].Payload, []byte(privateName)) || !cmscrypto.IsEncrypted(string(entries[0].Payload)) {
		t.Fatal("retry store contains plaintext audit values")
	}
	encoded, err := cmscrypto.DecryptString(string(entries[0].Payload))
	if err != nil {
		t.Fatal(err)
	}
	var original models.AuditLog
	if err := json.Unmarshal([]byte(encoded), &original); err != nil {
		t.Fatal(err)
	}
	if original.Action != models.AuditActionCreate || original.EntityType != "asset_folder" || original.UserID == nil || *original.UserID != fixtures.Admin.ID {
		t.Fatalf("lost detailed audit identity: %+v", original)
	}
	// A failed replay must retain the durable copy.
	if _, err := services.ReplayPendingAuditEvents(context.Background(), ""); err == nil {
		t.Fatal("expected replay failure while storage is unavailable")
	}
	retained, err := queue.Batch("", 100)
	if err != nil || len(retained) != 1 {
		t.Fatalf("failed replay discarded event: %+v, %v", retained, err)
	}
	failWrites = false
	if _, err := services.ReplayPendingAuditEvents(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash after PostgreSQL committed but before queue deletion.
	if err := queue.Put(entries[0].ID, entries[0].Payload); err != nil {
		t.Fatal(err)
	}
	if _, err := services.ReplayPendingAuditEvents(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	var saved []models.AuditLog
	if err := env.DB.Where("entity_type = ?", "asset_folder").Find(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if len(saved) != 1 || saved[0].ID != original.ID || !saved[0].CreatedAt.Equal(original.CreatedAt.Truncate(time.Microsecond)) {
		t.Fatalf("replay changed identity/time or duplicated event: %+v", saved)
	}
	values, _ := saved[0].NewValues.Data.(map[string]interface{})
	if values["name"] != privateName {
		t.Fatalf("replay lost detailed payload: %+v", values)
	}
	entries, err = queue.Batch("", 100)
	if err != nil || len(entries) != 0 {
		t.Fatalf("successful replay not acknowledged: %+v, %v", entries, err)
	}
}

func TestAuditTotalStorageFailureIsVisibleAndDoesNotSuppressFallback(t *testing.T) {
	env, fixtures := setupSeed(t)
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("blocked"), 0o600); err != nil {
		t.Fatal(err)
	}
	configureAuditTestSpool(t, blocked)
	if err := services.InitializeAuditSpool(); err == nil {
		t.Fatal("expected audit retry storage initialization to fail")
	}
	var output bytes.Buffer
	previousWriter := log.Writer()
	log.SetOutput(&output)
	t.Cleanup(func() { log.SetOutput(previousWriter) })
	attempts := 0
	const callback = "test:audit_total_failure"
	if err := env.DB.Callback().Create().Before("gorm:create").Register(callback, func(tx *gorm.DB) {
		if tx.Statement.Table == "audit_logs" {
			attempts++
			tx.AddError(errors.New("private database error detail"))
		}
	}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = env.DB.Callback().Create().Remove(callback) })
	response := env.Request(t, http.MethodPost, "/api/admin/site-1/assets/folders", map[string]string{"name": "Secret folder name"}, &fixtures.Admin)
	if response.Code != http.StatusCreated || attempts != 2 {
		t.Fatalf("failed detailed audit suppressed fallback: status=%d attempts=%d", response.Code, attempts)
	}
	logged := output.String()
	if !strings.Contains(logged, "audit_event_lost") || !strings.Contains(logged, "admin_mutation_audit_failed") {
		t.Fatalf("missing audit failure alarms: %s", logged)
	}
	if strings.Contains(logged, "Secret folder name") || strings.Contains(logged, "private database error detail") {
		t.Fatal("audit failure alarm leaked event values or database error details")
	}
}

func TestAuditReplayPreservesDeletedReferenceIdentity(t *testing.T) {
	env, _ := setupSeed(t)
	configureAuditTestSpool(t, t.TempDir())
	const deletedUserID = "e2c7c45c-48dd-4bfe-bbe8-76cd7f5fa530"
	const deletedSiteID = "deleted-audit-site"
	if err := services.NewAuditService().Log(deletedUserID, "update", "content", "original-entry", deletedSiteID, nil, map[string]interface{}{"title": "Preserved title"}, "", ""); err != nil {
		t.Fatalf("could not queue event with deleted references: %v", err)
	}
	if _, err := services.ReplayPendingAuditEvents(context.Background(), ""); err != nil {
		t.Fatalf("could not replay event after reference deletion: %v", err)
	}
	var saved models.AuditLog
	if err := env.DB.First(&saved, "entity_id = ?", "original-entry").Error; err != nil {
		t.Fatal(err)
	}
	values, _ := saved.NewValues.Data.(map[string]interface{})
	metadata, _ := values["_audit"].(map[string]interface{})
	if saved.UserID != nil || saved.SiteID != nil || metadata["original_user_id"] != deletedUserID || metadata["original_site_id"] != deletedSiteID || values["title"] != "Preserved title" {
		t.Fatalf("deleted references lost their audit identity: %+v", saved)
	}
}

func configureAuditTestSpool(t *testing.T, directory string) {
	t.Helper()
	cfg := services.GetConfig()
	previous := cfg.AuditSpoolDir
	cfg.AuditSpoolDir = directory
	t.Cleanup(func() { cfg.AuditSpoolDir = previous })
}
