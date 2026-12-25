// Package testdatabase provisions isolated PostgreSQL databases for regression tests.
package testdatabase

import (
	"context"
	"database/sql"
	"net"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	_ "github.com/lib/pq"
)

// IsolatedURL creates a disposable database using TEST_DATABASE_URL or Docker.
// It never resets the developer's CMS database.
func IsolatedURL(t testing.TB) string {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		if _, err := exec.LookPath("docker"); err != nil {
			t.Skip("Docker or TEST_DATABASE_URL required")
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		output, err := exec.CommandContext(ctx, "docker", "run", "--rm", "-d", "-e", "POSTGRES_PASSWORD=rollback-test", "-p", "127.0.0.1::5432", "postgres:17-alpine").CombinedOutput()
		if err != nil {
			t.Fatalf("start isolated PostgreSQL: %v %s", err, output)
		}
		container := strings.TrimSpace(string(output))
		t.Cleanup(func() { _ = exec.Command("docker", "stop", container).Run() })
		port, err := exec.CommandContext(ctx, "docker", "port", container, "5432/tcp").Output()
		if err != nil {
			t.Fatal(err)
		}
		_, number, err := net.SplitHostPort(strings.TrimSpace(string(port)))
		if err != nil {
			t.Fatal(err)
		}
		base = "postgres://postgres:rollback-test@127.0.0.1:" + number + "/postgres?sslmode=disable"
	}
	admin, err := sql.Open("postgres", base)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	deadline := time.Now().Add(45 * time.Second)
	for {
		if err = admin.Ping(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(200 * time.Millisecond)
	}
	name := "rollback_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		db, err := sql.Open("postgres", base)
		if err == nil {
			defer db.Close()
			_, _ = db.Exec("DROP DATABASE " + name + " WITH (FORCE)")
		}
	})
	connection, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	connection.Path = "/" + name
	return connection.String()
}
