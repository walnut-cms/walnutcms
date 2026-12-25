// Package migrations exposes the SQL migration set as an embedded filesystem
// so release binaries never depend on the process working directory.
package migrations

import "embed"

// FS contains all golang-migrate up/down migration files.
//
//go:embed *.sql
var FS embed.FS
