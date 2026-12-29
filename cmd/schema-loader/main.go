package main

import (
	"fmt"
	"io"
	"os"

	"ariga.io/atlas-provider-gorm/gormschema"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func main() {
	stmts, err := gormschema.New("postgres").Load(
		&models.Site{},
		&models.SiteLocale{},
		&models.User{},
		&models.InstanceSetupToken{},
		&models.InstanceState{},
		&models.SchemaCompatibilityState{},
		&models.MigrationReceipt{},
		&models.MigrationAttempt{},
		&models.DataMigrationProgress{},
		&models.TrustedReleaseManifest{},
		&models.RestoreRecoveryState{},
		&models.UserSession{},
		&models.AgentGrant{},
		&models.AgentGrantSite{},
		&models.AgentToken{},
		&models.AgentAuthorization{},
		&models.AgentIdempotencyKey{},
		&models.DeviceProofReplay{},
		&models.UserTOTPCredential{},
		&models.UserRecoveryCode{},
		&models.UserLoginChallenge{},
		&models.UserSite{},
		&models.PasswordResetToken{},
		&models.EmailVerificationToken{},
		&models.EmailOutboxMessage{},
		&models.SiteEmailOutboxMessage{},
		&models.Setting{},
		&models.AuditLog{},
		&models.Plugin{},
		&models.PluginConfig{},
		&models.PluginToken{},
		&models.PluginJob{},
		&models.PluginRun{},
		&models.PluginRunner{},
		&models.ImportRef{},
		&models.BackupRepository{},
		&models.BackupRun{},
		&models.RestoreRun{},
		&models.Asset{},
		&models.AssetTranslation{},
		&models.AssetVariant{},
		&models.AssetFolder{},
		&models.Role{},
		&models.RolePermission{},
		&models.SiteAPIKey{},
		&models.Form{},
		&models.FormResponse{},
		&models.FormTranslation{},
		&models.FormEmailSettings{},
		&models.FormEmailRecipient{},
		&models.WorkflowDefinition{},
		&models.WorkflowStage{},
		&models.WorkflowTransition{},
		&models.TaxonomyDefinition{},
		&models.TaxonomyTerm{},
		&models.TaxonomyTermTranslation{},
		&models.ContentType{},
		&models.ContentTypeTaxonomy{},
		&models.ContentTranslationGroup{},
		&models.ContentEntry{},
		&models.ContentPreviewToken{},
		&models.ContentVersion{},
		&models.ContentVersionTerm{},
		&models.ContentVersionAsset{},
		&models.ContentVersionReference{},
		&models.ContentSlugHistory{},
		&models.APICachePolicy{},
		&models.APIUsageHourly{},
		&models.WebhookEndpoint{},
		&models.WebhookEventSubscription{},
		&models.WebhookHeader{},
		&models.WebhookOutboxEvent{},
		&models.WebhookDelivery{},
		&models.WebhookAttempt{},
	)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load gorm schema: %v\n", err)
		os.Exit(1)
	}

	if _, err := io.WriteString(os.Stdout, stmts); err != nil {
		fmt.Fprintf(os.Stderr, "failed to write gorm schema: %v\n", err)
		os.Exit(1)
	}
}
