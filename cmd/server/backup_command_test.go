package main

import (
	"strings"
	"testing"
)

func TestBackupLocationFromEnvironment(t *testing.T) {
	for _, name := range []string{"BACKUP_PROVIDER", "BACKUP_ENDPOINT", "BACKUP_BUCKET", "BACKUP_PREFIX", "BACKUP_REGION", "BACKUP_ACCESS_KEY", "BACKUP_SECRET_KEY", "BACKUP_PASSWORD"} {
		t.Setenv(name, "")
	}
	if _, err := backupLocationFromEnvironment(); err == nil || !strings.Contains(err.Error(), "BACKUP_PROVIDER, BACKUP_ENDPOINT, BACKUP_BUCKET, BACKUP_ACCESS_KEY, BACKUP_SECRET_KEY") {
		t.Fatalf("missing settings: %v", err)
	}

	t.Setenv("BACKUP_PROVIDER", "nas")
	t.Setenv("BACKUP_ENDPOINT", "https://account.r2.cloudflarestorage.com/")
	t.Setenv("BACKUP_BUCKET", "backups-bucket")
	t.Setenv("BACKUP_ACCESS_KEY", "access")
	t.Setenv("BACKUP_SECRET_KEY", "secret")
	if _, err := backupLocationFromEnvironment(); err == nil || !strings.Contains(err.Error(), "r2 or s3") {
		t.Fatalf("unknown provider: %v", err)
	}

	t.Setenv("BACKUP_PROVIDER", "R2")
	t.Setenv("BACKUP_PASSWORD", "a long backup password")
	location, err := backupLocationFromEnvironment()
	if err != nil {
		t.Fatal(err)
	}
	repository := location.Repository()
	if repository.Location != "s3:https://account.r2.cloudflarestorage.com/backups-bucket/backups" || repository.Region != "auto" ||
		repository.Password != "a long backup password" || repository.AccessKey != "access" || repository.SecretKey != "secret" {
		t.Fatalf("repository = %+v", repository)
	}
}
