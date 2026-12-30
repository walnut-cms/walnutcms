package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/config"
	"github.com/walnut-cms/walnutcms/internal/crypto"
	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/logging"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/services/storage"
)

var (
	buildVersion = "dev"
	buildCommit  = "unknown"
	buildTime    = "unknown"
)

func handleCommand(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "serve":
		os.Args = append([]string{os.Args[0]}, args[1:]...)
		return false
	case "migrate":
		runMigrateCommand(args[1:])
		return true
	case "schema":
		runSchemaCommand(args[1:])
		return true
	case "release":
		runReleaseCommand(args[1:])
		return true
	case "plugin-runner":
		runPluginRunnerCommand()
		return true
	case "plugin-egress":
		runPluginEgressCommand()
		return true
	case "update-agent":
		runUpdateAgentCommand(args[1:])
		return true
	case "setup":
		runSetupCommand(args[1:])
		return true
	case "user":
		runUserCommand(args[1:])
		return true
	case "backup":
		runBackupCommand(args[1:])
		return true
	case "version":
		fmt.Printf("WalnutCMS %s\ncommit: %s\nbuilt: %s\n", buildVersion, buildCommit, buildTime)
		return true
	case "-bootstrap-admin", "--bootstrap-admin":
		logging.Fatal("-bootstrap-admin was removed; run 'walnutcms setup token create' and claim ownership at /setup")
		return true
	default:
		return false
	}
}

func runMigrateCommand(args []string) {
	flags := flag.NewFlagSet("migrate", flag.ContinueOnError)
	drain := flags.Bool("drain", false, "drain running application processes before migrating")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		logging.Fatal("usage: walnutcms migrate [--drain]")
	}
	runDatabaseCommand(func(cfg *config.Config) error {
		if *drain {
			return services.RunMigrationsWithMaintenance(context.Background(), cfg)
		}
		return database.RunMigrationsLocked()
	})
}

func runSchemaCommand(args []string) {
	if len(args) != 1 {
		logging.Fatal("usage: walnutcms schema check | repair-receipt | repair-attempt | repair-transaction | repair-nontransactional")
	}
	switch args[0] {
	case "check":
		runDatabaseCommand(func(_ *config.Config) error {
			if err := database.CheckSchemaVersion(); err != nil {
				return err
			}
			fmt.Println("Database schema and migration history are compatible with this WalnutCMS release.")
			return nil
		})
	case "repair-receipt":
		runSchemaRepairCommand(database.RepairCommittedMigrationCursor)
	case "repair-transaction":
		runSchemaRepairCommand(database.RepairRolledBackMigration)
	case "repair-nontransactional":
		runSchemaRepairCommand(database.RepairNonTransactionalMigration)
	case "repair-attempt":
		runSchemaRepairCommand(database.RepairUnstartedMigrationAttempts)
	default:
		logging.Fatal("usage: walnutcms schema check | repair-receipt | repair-attempt | repair-transaction | repair-nontransactional")
	}
}

// runReleaseCommand prints this build's compatibility metadata. Release
// publication stores the output as the signed compatibility artifact, so the
// metadata always matches the binary that is published with it.
func runReleaseCommand(args []string) {
	if len(args) != 1 || args[0] != "metadata" {
		logging.Fatal("usage: walnutcms release metadata")
	}
	metadata, err := database.ReleaseMetadata(buildVersion, buildCommit)
	if err == nil {
		err = metadata.Validate()
	}
	if err != nil {
		logging.Fatal("Invalid release metadata", "error", err)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(metadata); err != nil {
		logging.Fatal("Failed to write release metadata", "error", err)
	}
}

func runSchemaRepairCommand(repair func(string) error) {
	runDatabaseCommand(func(cfg *config.Config) error {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
		defer cancel()
		release, err := services.HoldSchemaRepairMaintenance(ctx, cfg.DatabaseURL)
		if err != nil {
			return err
		}
		defer release()
		return database.WithMigrationLock(func() error {
			return repair(cfg.DatabaseURL)
		})
	})
}

func runSetupCommand(args []string) {
	if len(args) == 0 {
		logging.Fatal("usage: walnutcms setup status | walnutcms setup token create")
	}
	switch args[0] {
	case "status":
		flags := flag.NewFlagSet("setup status", flag.ExitOnError)
		asJSON := flags.Bool("json", false, "print machine-readable JSON")
		_ = flags.Parse(args[1:])
		runDatabaseCommand(func(_ *config.Config) error {
			status, err := services.CurrentInstanceSetupStatus()
			if err != nil {
				return err
			}
			payload := map[string]interface{}{"state": status.State}
			if status.TokenExpiresAt != nil {
				payload["token_expires_at"] = status.TokenExpiresAt.UTC().Format(time.RFC3339)
			}
			if *asJSON {
				return json.NewEncoder(os.Stdout).Encode(payload)
			}
			fmt.Printf("Setup state: %s\n", status.State)
			if status.TokenExpiresAt != nil {
				fmt.Printf("Token expires: %s\n", status.TokenExpiresAt.UTC().Format(time.RFC3339))
			}
			return nil
		})
	case "token":
		if len(args) < 2 || args[1] != "create" {
			logging.Fatal("usage: walnutcms setup token create [--ttl=1h] [--rotate] [--quiet]")
		}
		flags := flag.NewFlagSet("setup token create", flag.ExitOnError)
		ttl := flags.Duration("ttl", services.DefaultSetupTokenTTL, "token lifetime")
		rotate := flags.Bool("rotate", false, "revoke an existing token and create another")
		quiet := flags.Bool("quiet", false, "print only the raw token")
		_ = flags.Parse(args[2:])
		runDatabaseCommand(func(cfg *config.Config) error {
			record, token, err := services.CreateInstanceSetupToken(database.GetDB(), *ttl, *rotate)
			if errors.Is(err, services.ErrInstanceAlreadyInitialized) {
				return fmt.Errorf("instance is already initialized; setup tokens cannot be created")
			}
			if errors.Is(err, services.ErrActiveSetupTokenExists) {
				return fmt.Errorf("an active setup token already exists; use --rotate only if its raw value was lost")
			}
			if err != nil {
				return err
			}
			if *quiet {
				fmt.Println(token)
				return nil
			}
			setupURL := strings.TrimRight(cfg.AppURL, "/") + "/setup"
			fmt.Printf("Setup token: %s\n", token)
			fmt.Printf("Expires: %s\n", record.ExpiresAt.UTC().Format(time.RFC3339))
			fmt.Printf("Claim ownership: %s\n", setupURL)
			fmt.Println("This token is shown once and is not stored in plaintext.")
			return nil
		})
	default:
		logging.Fatal("usage: walnutcms setup status | walnutcms setup token create")
	}
}

func runUserCommand(args []string) {
	if len(args) != 2 || args[0] != "reset-password" {
		logging.Fatal("usage: walnutcms user reset-password EMAIL")
	}
	runDatabaseCommand(func(cfg *config.Config) error {
		link, expiresAt, err := services.CreatePasswordResetLink(args[1], cfg.AppURL)
		if err != nil {
			return err
		}
		fmt.Printf("Password reset link: %s\n", link)
		fmt.Printf("Expires: %s\n", expiresAt.UTC().Format(time.RFC3339))
		fmt.Println("The link works once. Anyone who has it can set this account's password.")
		return nil
	})
}

func runDatabaseCommand(command func(*config.Config) error) {
	cfg, err := config.Load()
	if err != nil {
		logging.Fatal("Failed to load config", "error", err)
	}
	configureLogging(cfg)
	crypto.Init(cfg.AppEncryptionKey)
	configureLocalStorage(cfg)
	if err := database.ConnectWithPool(context.Background(), cfg.DatabaseURL, cfg.DBMaxOpenConns, cfg.DBMaxIdleConns, cfg.DBConnMaxLifetime, cfg.DBConnMaxIdleTime); err != nil {
		logging.Fatal("Failed to connect to database", "error", err)
	}
	if err := command(cfg); err != nil {
		logging.Fatal("Command failed", "error", err)
	}
}

// configureLocalStorage points the local storage provider at LOCAL_STORAGE_DIR.
// Sites that use it fail their storage operations with a clear error when the
// directory is not set.
func configureLocalStorage(cfg *config.Config) {
	if err := storage.ConfigureLocal(cfg.LocalStorageDir, cfg.AppURL); err != nil {
		logging.Fatal("Failed to configure local storage", "error", err)
	}
}
