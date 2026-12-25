package database

import (
	"slices"
	"testing"
)

func TestPostgresToolConnectionKeepsThePasswordOffTheCommandLine(t *testing.T) {
	for _, test := range []struct {
		name, url, connection string
		environment           []string
	}{
		{"password", "postgres://cms:p%40ss%2Fword@db:5432/cms?sslmode=disable", "postgres://cms@db:5432/cms?sslmode=disable", []string{"PGPASSWORD=p@ss/word"}},
		{"no password", "postgres://cms@db/cms", "postgres://cms@db/cms", nil},
		{"key and value form", "host=db dbname=cms", "host=db dbname=cms", nil},
	} {
		t.Run(test.name, func(t *testing.T) {
			connection, environment := PostgresToolConnection(test.url)
			if connection != test.connection || !slices.Equal(environment, test.environment) {
				t.Fatalf("got %q %q", connection, environment)
			}
		})
	}
}
