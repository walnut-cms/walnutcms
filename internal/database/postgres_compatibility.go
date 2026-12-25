package database

import (
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

var postgresVersionPattern = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)

type PostgresToolVersionOutput func(context.Context, string) ([]byte, error)

var postgresClientTools = []string{"pg_dump", "pg_restore"}

// ValidatePostgresClientCompatibility ensures backup and restore tools are not
// older than the connected server. pg_dump refuses newer servers, and an old
// pg_restore may not understand archives produced by the required dump client.
func ValidatePostgresClientCompatibility(ctx context.Context, db *gorm.DB) error {
	return ValidatePostgresClientTools(ctx, db, func(ctx context.Context, tool string) ([]byte, error) {
		return exec.CommandContext(ctx, tool, "--version").CombinedOutput()
	}, postgresClientTools...)
}

// ValidatePostgresClientTools checks only the named client tools. Callers run
// it immediately before they use the tools, so a missing or outdated client
// disables that operation instead of the whole process.
func ValidatePostgresClientTools(ctx context.Context, db *gorm.DB, output PostgresToolVersionOutput, tools ...string) error {
	if db == nil {
		return fmt.Errorf("database is not connected")
	}
	var serverVersionNum string
	if err := db.WithContext(ctx).Raw("SHOW server_version_num").Row().Scan(&serverVersionNum); err != nil {
		return fmt.Errorf("read PostgreSQL server version: %w", err)
	}
	serverRelease, err := postgresServerRelease(serverVersionNum)
	if err != nil {
		return err
	}
	return validatePostgresClientReleases(ctx, serverRelease, output, tools)
}

func validatePostgresClientReleases(ctx context.Context, serverRelease int, output PostgresToolVersionOutput, tools []string) error {
	for _, tool := range tools {
		versionOutput, err := output(ctx, tool)
		if err != nil {
			return fmt.Errorf("run %s --version: %w", tool, err)
		}
		clientRelease, err := postgresToolRelease(string(versionOutput))
		if err != nil {
			return fmt.Errorf("parse %s version: %w", tool, err)
		}
		if clientRelease < serverRelease {
			return fmt.Errorf(
				"%s %s is older than PostgreSQL %s; install a matching or newer PostgreSQL client",
				tool,
				postgresReleaseLabel(clientRelease),
				postgresReleaseLabel(serverRelease),
			)
		}
	}
	return nil
}

func postgresServerRelease(versionNum string) (int, error) {
	versionNum = strings.TrimSpace(versionNum)
	number, err := strconv.Atoi(versionNum)
	if err != nil || number <= 0 {
		return 0, fmt.Errorf("PostgreSQL returned an invalid server version %q", versionNum)
	}
	return number / 100, nil
}

func postgresToolRelease(output string) (int, error) {
	version := postgresVersionPattern.FindString(output)
	if version == "" {
		return 0, fmt.Errorf("invalid PostgreSQL client version %q", strings.TrimSpace(output))
	}
	parts := strings.SplitN(version, ".", 2)
	major, err := strconv.Atoi(parts[0])
	if err != nil || major <= 0 {
		return 0, fmt.Errorf("invalid PostgreSQL client version %q", version)
	}
	if major >= 10 {
		return major * 100, nil
	}
	if len(parts) != 2 {
		return 0, fmt.Errorf("legacy PostgreSQL client version lacks a minor release: %q", version)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil || minor < 0 {
		return 0, fmt.Errorf("invalid PostgreSQL client version %q", version)
	}
	return major*100 + minor, nil
}

func postgresReleaseLabel(release int) string {
	if release >= 1000 {
		return strconv.Itoa(release / 100)
	}
	return fmt.Sprintf("%d.%d", release/100, release%100)
}
