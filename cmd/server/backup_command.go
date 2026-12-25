package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const backupUsage = `usage:
  walnutcms backup list [--json]
  walnutcms backup restore <backup-id|latest>
  walnutcms backup activate

list and restore read the bucket from BACKUP_PROVIDER (r2 or s3),
BACKUP_ENDPOINT, BACKUP_BUCKET, BACKUP_ACCESS_KEY and BACKUP_SECRET_KEY,
plus BACKUP_PREFIX, BACKUP_REGION and BACKUP_PASSWORD when they are used.`

// runBackupCommand restores a backup onto a new server. Backups of a running
// server are managed in Settings > Backups.
func runBackupCommand(args []string) {
	if len(args) == 0 {
		logging.Fatal(backupUsage)
	}
	switch args[0] {
	case "list":
		asJSON := len(args) == 2 && args[1] == "--json"
		if len(args) > 2 || (len(args) == 2 && !asJSON) {
			logging.Fatal(backupUsage)
		}
		if err := listBackups(asJSON); err != nil {
			logging.Fatal("Command failed", "error", err)
		}
	case "restore":
		if len(args) != 2 {
			logging.Fatal(backupUsage)
		}
		refuseRoot()
		runDatabaseCommand(func(cfg *config.Config) error { return restoreBackup(cfg, args[1]) })
	case "activate":
		if len(args) != 1 {
			logging.Fatal(backupUsage)
		}
		runDatabaseCommand(func(*config.Config) error {
			err := services.ActivateInstance(database.GetDB())
			if errors.Is(err, services.ErrNotPaused) {
				fmt.Println("This server is already active.")
				return nil
			}
			if err != nil {
				return err
			}
			fmt.Println("This server is active. Email, webhooks, plugins and scheduled work have started.")
			return nil
		})
	default:
		logging.Fatal(backupUsage)
	}
}

// refuseRoot keeps restored media and plugin files owned by the account that
// runs WalnutCMS, which could not change files written by root.
func refuseRoot() {
	if os.Geteuid() == 0 {
		logging.Fatal("Run this command as the account that runs WalnutCMS, for example: sudo -u walnutcms walnutcms backup restore latest")
	}
}

// backupLocationFromEnvironment reads where the backups are. A new server has
// no saved settings yet.
func backupLocationFromEnvironment() (services.BackupLocation, error) {
	location := services.BackupLocation{
		Provider:  strings.ToLower(strings.TrimSpace(os.Getenv("BACKUP_PROVIDER"))),
		Endpoint:  os.Getenv("BACKUP_ENDPOINT"),
		Bucket:    strings.TrimSpace(os.Getenv("BACKUP_BUCKET")),
		Prefix:    os.Getenv("BACKUP_PREFIX"),
		Region:    strings.TrimSpace(os.Getenv("BACKUP_REGION")),
		AccessKey: os.Getenv("BACKUP_ACCESS_KEY"),
		SecretKey: os.Getenv("BACKUP_SECRET_KEY"),
		Password:  os.Getenv("BACKUP_PASSWORD"),
	}
	var missing []string
	for _, required := range []struct{ name, value string }{
		{"BACKUP_PROVIDER", location.Provider},
		{"BACKUP_ENDPOINT", location.Endpoint},
		{"BACKUP_BUCKET", location.Bucket},
		{"BACKUP_ACCESS_KEY", location.AccessKey},
		{"BACKUP_SECRET_KEY", location.SecretKey},
	} {
		if strings.TrimSpace(required.value) == "" {
			missing = append(missing, required.name)
		}
	}
	if len(missing) > 0 {
		return location, fmt.Errorf("set %s", strings.Join(missing, ", "))
	}
	if location.Provider != string(models.StorageProviderR2) && location.Provider != string(models.StorageProviderS3) {
		return location, fmt.Errorf("BACKUP_PROVIDER must be r2 or s3")
	}
	return location, nil
}

func storedBackups(ctx context.Context) ([]models.BackupRun, services.BackupLocation, error) {
	location, err := backupLocationFromEnvironment()
	if err != nil {
		return nil, location, err
	}
	backups, err := services.ListStoredBackups(ctx, location.Repository())
	return backups, location, err
}

func listBackups(asJSON bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	backups, _, err := storedBackups(ctx)
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(os.Stdout).Encode(backups)
	}
	if len(backups) == 0 {
		fmt.Println("No backups found.")
		return nil
	}
	table := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "ID\tCREATED\tTRIGGER\tSIZE")
	for _, backup := range backups {
		fmt.Fprintf(table, "%s\t%s\t%s\t%s\n", backup.ID, backup.CreatedAt.UTC().Format("2006-01-02 15:04 UTC"),
			backup.TriggerSource, formatBytes(backup.TotalSizeBytes))
	}
	return table.Flush()
}

func restoreBackup(cfg *config.Config, id string) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	backups, location, err := storedBackups(ctx)
	if err != nil {
		return err
	}
	var backup *models.BackupRun
	for index := range backups {
		if id == backups[index].ID || (id == "latest" && index == 0) {
			backup = &backups[index]
			break
		}
	}
	if backup == nil {
		return fmt.Errorf("backup %q is not in this bucket; run 'walnutcms backup list'", id)
	}

	if err := database.RunMigrationsLocked(); err != nil {
		return err
	}
	services.InitConfig(cfg)
	initializer, _ := newSharedInitializer(cfg)
	startupLockDB, closeStartupLock, err := openCoordinationPool(cfg, 1)
	if err != nil {
		return err
	}
	if err := errors.Join(initializer.Run(startupLockDB, database.GetDB()), closeStartupLock()); err != nil {
		return err
	}
	services.GetBackupCoordinator().SetSharedInitializer(initializer)

	fmt.Printf("Restoring the backup from %s.\n", backup.CreatedAt.UTC().Format(time.RFC1123))
	if err := services.GetBackupCoordinator().RestoreOntoNewServer(ctx, location.Repository(), *backup, func(step string) {
		fmt.Println(step)
	}); err != nil {
		return err
	}
	fmt.Println("Restored. This server is paused: it sends no email, delivers no webhooks and runs no plugins or scheduled work.")
	fmt.Println("Stop the old server, then run 'walnutcms backup activate' or choose Activate in the dashboard.")
	fmt.Println("Backups are off on this server. Turn them on in Settings > Backups after activating it.")
	return nil
}

func formatBytes(size int64) string {
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	value, exponent := float64(size)/unit, 0
	for value >= unit && exponent < 4 {
		value /= unit
		exponent++
	}
	return fmt.Sprintf("%.1f %ciB", value, "KMGTP"[exponent])
}
