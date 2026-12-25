package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

type seedSummary struct {
	SiteID             string `json:"site_id"`
	SecondarySiteID    string `json:"secondary_site_id"`
	SuperAdminEmail    string `json:"super_admin_email"`
	SuperAdminPassword string `json:"super_admin_password"`
	AdminEmail         string `json:"admin_email"`
	AdminPassword      string `json:"admin_password"`
	FormSlug           string `json:"form_slug"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() (runErr error) {
	// Seeding empties every table, so it never falls back to DATABASE_URL.
	if os.Getenv("TEST_DATABASE_URL") == "" {
		return errors.New("TEST_DATABASE_URL is required: e2e seeding erases the database it points to")
	}

	env, err := testsupport.SetupMain()
	if err != nil {
		return fmt.Errorf("setup test environment: %w", err)
	}
	defer func() {
		runErr = errors.Join(runErr, env.Close())
	}()

	if err := env.ResetDB(); err != nil {
		return fmt.Errorf("reset database: %w", err)
	}

	fixtures, err := env.SeedFixtures()
	if err != nil {
		return fmt.Errorf("seed fixtures: %w", err)
	}

	if err := json.NewEncoder(os.Stdout).Encode(seedSummary{
		SiteID:             fixtures.Site.ID,
		SecondarySiteID:    fixtures.SecondarySite.ID,
		SuperAdminEmail:    fixtures.SuperAdmin.Email,
		SuperAdminPassword: "correct-horse-battery",
		AdminEmail:         fixtures.Admin.Email,
		AdminPassword:      "correct-horse-battery",
		FormSlug:           fixtures.Form.Slug,
	}); err != nil {
		return fmt.Errorf("write seed summary: %w", err)
	}

	fmt.Fprintln(os.Stderr, "E2E fixtures seeded")
	return nil
}
