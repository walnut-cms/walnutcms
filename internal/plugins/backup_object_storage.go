package plugins

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/walnut-cms/walnutcms/internal/restic"
	"github.com/walnut-cms/walnutcms/internal/valueconv"
)

var backupLookPath = exec.LookPath

func SetBackupLookPathForTests(fn func(string) (string, error)) func() {
	previous := backupLookPath
	backupLookPath = fn
	return func() {
		backupLookPath = previous
	}
}

type BackupObjectStoragePlugin struct{}

func NewBackupObjectStoragePlugin() *BackupObjectStoragePlugin {
	return &BackupObjectStoragePlugin{}
}

func (p *BackupObjectStoragePlugin) Descriptor() Descriptor {
	return Descriptor{
		ID:           BackupPluginID,
		Name:         "Backups",
		Description:  "Incremental backups of the database and local media in S3-compatible object storage.",
		Kind:         "builtin",
		Source:       "core",
		Version:      "1.0.0",
		Capabilities: []string{"backup.create", "backup.restore"},
	}
}

func (p *BackupObjectStoragePlugin) Start(_ context.Context, config GlobalConfig) error {
	status := p.ConfigStatus(config)
	if !status.IsConfigured {
		return fmt.Errorf("%w: %s", ErrNotConfigured, strings.Join(status.Missing, ", "))
	}
	if _, err := backupLookPath("pg_dump"); err != nil {
		return fmt.Errorf("pg_dump is not available on PATH")
	}
	if _, err := backupLookPath("pg_restore"); err != nil {
		return fmt.Errorf("pg_restore is not available on PATH")
	}
	if _, err := backupLookPath(restic.Executable); err != nil {
		return fmt.Errorf("%s is not available on PATH", restic.Executable)
	}
	return nil
}

func (p *BackupObjectStoragePlugin) Stop(context.Context) error {
	return nil
}

func (p *BackupObjectStoragePlugin) ConfigStatus(config GlobalConfig) ConfigStatus {
	publicConfig := config.Public
	secrets := config.Secrets

	missing := make([]string, 0, 8)
	provider := strings.TrimSpace(valueconv.String(publicConfig["provider"]))
	if provider != "r2" && provider != "s3" {
		missing = append(missing, "provider")
	}
	if strings.TrimSpace(valueconv.String(publicConfig["bucket"])) == "" {
		missing = append(missing, "bucket")
	}
	if strings.TrimSpace(valueconv.String(publicConfig["endpoint"])) == "" {
		missing = append(missing, "endpoint")
	}
	if provider == "s3" && strings.TrimSpace(valueconv.String(publicConfig["region"])) == "" {
		missing = append(missing, "region")
	}
	if strings.TrimSpace(secrets["access_key"]) == "" {
		missing = append(missing, "access_key")
	}
	if strings.TrimSpace(secrets["secret_key"]) == "" {
		missing = append(missing, "secret_key")
	}
	if parsePositiveInt(publicConfig["schedule_value"]) <= 0 {
		missing = append(missing, "schedule_value")
	}
	if !isAllowedUnit(strings.TrimSpace(valueconv.String(publicConfig["schedule_unit"])), []string{"hours", "days", "weeks", "months"}) {
		missing = append(missing, "schedule_unit")
	}
	if parsePositiveInt(publicConfig["retention_value"]) <= 0 {
		missing = append(missing, "retention_value")
	}
	if !isAllowedUnit(strings.TrimSpace(valueconv.String(publicConfig["retention_unit"])), []string{"days", "weeks", "months"}) {
		missing = append(missing, "retention_unit")
	}

	return ConfigStatus{
		IsConfigured: len(missing) == 0,
		Missing:      missing,
	}
}

func (p *BackupObjectStoragePlugin) Detail(config GlobalConfig) map[string]interface{} {
	detail := map[string]interface{}{
		"provider":              valueconv.String(config.Public["provider"]),
		"bucket":                valueconv.String(config.Public["bucket"]),
		"endpoint":              valueconv.String(config.Public["endpoint"]),
		"region":                valueconv.String(config.Public["region"]),
		"prefix":                valueconv.String(config.Public["prefix"]),
		"schedule_value":        parsePositiveInt(config.Public["schedule_value"]),
		"schedule_unit":         valueconv.String(config.Public["schedule_unit"]),
		"retention_value":       parsePositiveInt(config.Public["retention_value"]),
		"retention_unit":        valueconv.String(config.Public["retention_unit"]),
		"next_scheduled_at":     valueconv.String(config.Public["next_scheduled_at"]),
		"access_key_configured": strings.TrimSpace(config.Secrets["access_key"]) != "",
		"secret_key_configured": strings.TrimSpace(config.Secrets["secret_key"]) != "",
	}
	return detail
}

func parsePositiveInt(value interface{}) int {
	switch typedValue := value.(type) {
	case int:
		if typedValue > 0 {
			return typedValue
		}
	case float64:
		if int(typedValue) > 0 {
			return int(typedValue)
		}
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(typedValue))
		if err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}

func isAllowedUnit(value string, allowed []string) bool {
	for _, item := range allowed {
		if value == item {
			return true
		}
	}
	return false
}
