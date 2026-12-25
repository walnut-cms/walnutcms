package database

import (
	"context"
	"strings"
	"testing"
)

func TestPostgresReleaseParsing(t *testing.T) {
	serverCases := map[string]int{"180004": 1800, "90624": 906}
	for input, want := range serverCases {
		got, err := postgresServerRelease(input)
		if err != nil || got != want {
			t.Fatalf("postgresServerRelease(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
	toolCases := map[string]int{
		"pg_dump (PostgreSQL) 18.4 (Debian 18.4-1.pgdg12+1)": 1800,
		"pg_restore (PostgreSQL) 9.6.24":                     906,
	}
	for input, want := range toolCases {
		got, err := postgresToolRelease(input)
		if err != nil || got != want {
			t.Fatalf("postgresToolRelease(%q) = %d, %v; want %d", input, got, err, want)
		}
	}
}

func TestValidatePostgresClientReleases(t *testing.T) {
	output := func(versions map[string]string) PostgresToolVersionOutput {
		return func(_ context.Context, tool string) ([]byte, error) {
			return []byte(tool + " (PostgreSQL) " + versions[tool]), nil
		}
	}
	if err := validatePostgresClientReleases(context.Background(), 1800, output(map[string]string{
		"pg_dump": "18.4", "pg_restore": "19.1",
	}), postgresClientTools); err != nil {
		t.Fatalf("compatible clients were rejected: %v", err)
	}

	err := validatePostgresClientReleases(context.Background(), 1900, output(map[string]string{
		"pg_dump": "18.4", "pg_restore": "19.1",
	}), postgresClientTools)
	if err == nil || !strings.Contains(err.Error(), "pg_dump 18 is older than PostgreSQL 19") {
		t.Fatalf("older dump client error = %v", err)
	}

	err = validatePostgresClientReleases(context.Background(), 1800, output(map[string]string{
		"pg_dump": "18.4", "pg_restore": "17.6",
	}), postgresClientTools)
	if err == nil || !strings.Contains(err.Error(), "pg_restore 17 is older than PostgreSQL 18") {
		t.Fatalf("older restore client error = %v", err)
	}
}
