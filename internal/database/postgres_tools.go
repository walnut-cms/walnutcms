package database

import "net/url"

// PostgresToolConnection prepares a database URL for pg_dump, pg_restore, and
// createdb. It returns the URL without its password, for the command line, and
// the environment that carries the password, so other users of the server never
// see it in the process list. The URL has to be an argument: these tools read
// PGDATABASE as a plain database name and would connect to a local socket.
func PostgresToolConnection(databaseURL string) (string, []string) {
	parsed, err := url.Parse(databaseURL)
	if err != nil || parsed.User == nil {
		return databaseURL, nil
	}
	password, found := parsed.User.Password()
	if !found {
		return databaseURL, nil
	}
	parsed.User = url.User(parsed.User.Username())
	return parsed.String(), []string{"PGPASSWORD=" + password}
}
