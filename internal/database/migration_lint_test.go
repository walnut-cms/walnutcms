package database

import (
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/migrations"
)

func TestMigrationSafetyCheckFlagsChangesThatBreakOlderReleases(t *testing.T) {
	for sql, want := range map[string]string{
		`ALTER TABLE "sites" DROP COLUMN "legacy";`:                                                   "drops a column",
		`ALTER TABLE "sites" RENAME COLUMN "name" TO "title";`:                                        "renames",
		`ALTER TABLE "sites" ALTER COLUMN "name" TYPE varchar(40);`:                                   "changes a column type",
		`ALTER TABLE "sites" ALTER COLUMN "name" SET NOT NULL;`:                                       "required",
		`ALTER TABLE "sites" ADD COLUMN "tier" text NOT NULL;`:                                        "without a default",
		`ALTER TABLE "sites" ADD CONSTRAINT "chk" CHECK (tier <> '');`:                                "constraint",
		`CREATE UNIQUE INDEX "idx_sites_domain" ON "sites" ("domain");`:                               "uniqueness",
		`DROP TABLE "legacy_widgets";`:                                                                "drops an object",
		`DELETE FROM "sessions";`:                                                                     "deletes rows",
		"ALTER TABLE \"a\" ADD COLUMN \"x\" text, DROP COLUMN \"y\";":                                 "drops a column",
		`ALTER TABLE "sites" ADD COLUMN "tier" text NOT NULL DEFAULT 'free', ADD COLUMN "note" text;`: "",
		`ALTER TABLE "sites" DROP CONSTRAINT "chk_old";`:                                              "",
		`CREATE TABLE "widgets" ("id" uuid NOT NULL); ALTER TABLE "widgets" ADD CONSTRAINT "fk" FOREIGN KEY ("id") REFERENCES "sites" ("id"); CREATE UNIQUE INDEX "u" ON "widgets" ("id");`: "",
		`-- DROP TABLE "sites";
		COMMENT ON TABLE "sites" IS 'DROP COLUMN name; DELETE FROM x';`: "",
	} {
		findings := LintMigrationSQL([]byte(sql))
		if want == "" {
			if len(findings) != 0 {
				t.Errorf("%s: unexpected findings %+v", sql, findings)
			}
			continue
		}
		if len(findings) == 0 || !strings.Contains(findings[0].Reason, want) {
			t.Errorf("%s: findings %+v, want %q", sql, findings, want)
		}
	}
}

// Every flagged statement in an embedded migration needs a compatibility
// review in migrations.Reviews, so a destructive change is a deliberate,
// visible decision that sets the rollback floor when it breaks older releases.
func TestEmbeddedMigrationsHaveCompatibilityReviews(t *testing.T) {
	catalog, err := EmbeddedMigrationCatalog()
	if err != nil {
		t.Fatal(err)
	}
	known := map[int64]bool{}
	for _, definition := range catalog {
		known[definition.ID] = true
		body, err := migrations.FS.ReadFile(definition.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, reviewed := migrations.Reviews[definition.ID]; reviewed {
			continue
		}
		for _, finding := range LintMigrationSQL(body) {
			t.Errorf("%s %s:\n  %s\nAdd a migrations.Reviews entry for %d that records whether older releases still work.",
				definition.Name, finding.Reason, finding.Statement, definition.ID)
		}
	}
	for id, review := range migrations.Reviews {
		if !known[id] {
			t.Errorf("migration review %d has no embedded migration", id)
		}
		if strings.TrimSpace(review.Reason) == "" {
			t.Errorf("migration review %d needs a reason", id)
		}
	}
}

func TestReleaseMetadataIsPublishable(t *testing.T) {
	metadata, err := ReleaseMetadata("v1.0.0", "commit")
	if err != nil {
		t.Fatal(err)
	}
	if err := metadata.Validate(); err != nil {
		t.Fatalf("compiled release metadata is invalid: %v", err)
	}
	for _, migration := range metadata.Migrations {
		if migration.BreaksOlderReleases != migrations.BreaksOlderReleasesAt(migration.ID) {
			t.Fatalf("migration %d compatibility review was not published", migration.ID)
		}
	}
}
