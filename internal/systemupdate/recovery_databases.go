package systemupdate

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"gorm.io/gorm"
)

// A recovery point is only trusted after its dump has been restored into a
// separate scratch database. An operator can name that database and the
// connections used for restores. A Compose installation needs no configuration:
// it uses the application's own server and role, and creates the databases
// beside the application's.

// scratchDatabaseURL returns the database that recovery points are tested in.
// databaseID keeps installations that share one server apart.
func (a *Agent) scratchDatabaseURL(databaseID string) (string, error) {
	configured, err := readEnvironmentValue(a.config.NativeEnvFile, "WALNUTCMS_RECOVERY_TEST_DATABASE_URL")
	if err == nil || a.deploymentMode() != "compose" {
		return configured, err
	}
	production, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
	if err != nil {
		return "", err
	}
	return siblingDatabaseURL(production, scratchDatabaseName(databaseID))
}

const scratchDatabasePrefix = "walnutcms_recovery_"

func scratchDatabaseName(databaseID string) string {
	return scratchDatabasePrefix + strings.ReplaceAll(databaseID, "-", "")
}

func siblingDatabaseURL(databaseURL, name string) (string, error) {
	parsed, err := url.Parse(databaseURL)
	if err != nil || parsed.Host == "" {
		return "", errors.New("DATABASE_URL is not a PostgreSQL URL")
	}
	parsed.Path = "/" + name
	// These parameters win over the path. The others stay exactly as written:
	// PostgreSQL tools do not read a re-encoded "+" as a space.
	parsed.RawQuery = strings.Join(slices.DeleteFunc(strings.Split(parsed.RawQuery, "&"), func(parameter string) bool {
		key, _, _ := strings.Cut(parameter, "=")
		key, err := url.QueryUnescape(key)
		return err == nil && (key == "dbname" || key == "database")
	}), "&")
	return parsed.String(), nil
}

// connectedDatabase asks the server which database a connection opened. The
// connection's URL does not settle that: parameters and connection poolers can
// lead to another one.
func connectedDatabase(ctx context.Context, db *gorm.DB) (string, error) {
	var name string
	err := db.WithContext(ctx).Raw("SELECT current_database()").Scan(&name).Error
	return name, err
}

// checkScratchDatabase refuses a scratch connection that opens anything but a
// scratch database, because testing a recovery point replaces what is in it.
func checkScratchDatabase(ctx context.Context, production, scratch *gorm.DB) error {
	productionName, err := connectedDatabase(ctx, production)
	if err != nil {
		return err
	}
	scratchName, err := connectedDatabase(ctx, scratch)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(scratchName, scratchDatabasePrefix) || scratchName == productionName {
		return fmt.Errorf("the scratch-restore connection opens the database %q; it needs a separate %s* database", scratchName, scratchDatabasePrefix)
	}
	return nil
}

// ensureScratchDatabase creates the scratch database that scratchDatabaseURL
// falls back to. A configured one is the operator's to create.
func (a *Agent) ensureScratchDatabase(ctx context.Context, db *gorm.DB, databaseID string) error {
	if _, err := readEnvironmentValue(a.config.NativeEnvFile, "WALNUTCMS_RECOVERY_TEST_DATABASE_URL"); err == nil || a.deploymentMode() != "compose" {
		return nil
	}
	name := scratchDatabaseName(databaseID)
	var exists bool
	if err := db.WithContext(ctx).Raw("SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = ?)", name).Scan(&exists).Error; err != nil {
		return err
	}
	if exists {
		return nil
	}
	if err := db.WithContext(ctx).Exec("CREATE DATABASE " + pgx.Identifier{name}.Sanitize()).Error; err != nil {
		return fmt.Errorf("create the database that backups are tested in: %w. Create an empty database named %s and set WALNUTCMS_RECOVERY_TEST_DATABASE_URL to it in .env", err, name)
	}
	return nil
}

// recoveryDatabaseURL returns a connection that restores use to create and run
// a separate database.
func (a *Agent) recoveryDatabaseURL(key string) (string, error) {
	configured, err := readEnvironmentValue(a.config.NativeEnvFile, key)
	if err == nil || a.deploymentMode() != "compose" {
		return configured, err
	}
	production, err := readEnvironmentValue(a.config.NativeEnvFile, "DATABASE_URL")
	if err != nil {
		return "", errors.New("DATABASE_URL is missing from the installation environment")
	}
	return production, nil
}
