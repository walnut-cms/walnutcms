package systemupdate

import (
	"context"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/database"
	"github.com/walnut-cms/walnutcms/internal/testdatabase"
)

func openTestDatabase(t *testing.T, connection string) *gorm.DB {
	t.Helper()
	db, err := database.OpenWithPool(context.Background(), connection, 2, 1, time.Minute, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pool.Close() })
	return db
}

func TestSiblingDatabaseURLNamesOnlyTheSibling(t *testing.T) {
	for source, want := range map[string]string{
		"postgres://cms:p%40ss@db:5432/live":                                  "postgres://cms:p%40ss@db:5432/other",
		"postgres://cms@db/live?sslmode=require":                              "postgres://cms@db/other?sslmode=require",
		"postgres://cms@db/live?dbname=live":                                  "postgres://cms@db/other",
		"postgres://cms@db?sslmode=require&db%6Eame=live&database=live":       "postgres://cms@db/other?sslmode=require",
		"postgres://cms@db/live?options=-c%20search_path%3Dcms&dbname=live&a": "postgres://cms@db/other?options=-c%20search_path%3Dcms&a",
	} {
		if got, err := siblingDatabaseURL(source, "other"); err != nil || got != want {
			t.Errorf("sibling of %s = %q, %v; want %q", source, got, err, want)
		}
	}
	if _, err := siblingDatabaseURL("host=db dbname=live", "other"); err == nil {
		t.Error("a connection string that is not a URL was accepted")
	}
}

// A dbname parameter overrides the database in a URL's path.
func TestRecoveryPointsAreNeverTestedInTheLiveDatabase(t *testing.T) {
	const id = "0198c5a2-7a4e-7cc3-9d7e-1f2a3b4c5d6e"
	ctx := context.Background()
	connection, err := url.Parse(testdatabase.IsolatedURL(t))
	if err != nil {
		t.Fatal(err)
	}
	live := strings.TrimPrefix(connection.Path, "/")
	connection.RawQuery += "&dbname=" + live
	production := openTestDatabase(t, connection.String())

	agent, _ := composeInstallation(t, "DATABASE_URL='"+connection.String()+"'\n", "v1.2.0")
	if err := agent.ensureScratchDatabase(ctx, production, id); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { production.Exec("DROP DATABASE " + scratchDatabaseName(id) + " WITH (FORCE)") })
	scratchURL, err := agent.scratchDatabaseURL(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkScratchDatabase(ctx, production, openTestDatabase(t, scratchURL)); err != nil {
		t.Fatalf("the created scratch database was refused: %v", err)
	}

	// A configured scratch URL is the operator's, so it is checked instead.
	connection.Path = "/" + scratchDatabaseName(id)
	err = agent.verifyScratchRestore(ctx, production, connection.String(), filepath.Join(t.TempDir(), "missing.dump"), RecoveryPoint{})
	if err == nil || !strings.Contains(err.Error(), live) {
		t.Fatalf("a scratch connection to the live database was not refused: %v", err)
	}
}
