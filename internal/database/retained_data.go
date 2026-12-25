package database

import (
	"errors"
	"sort"
	"strings"

	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/apperror"
)

// ErrRetainedNewerData reports that an operation would rewrite or remove data
// written by a newer release than the one running after a rollback.
var ErrRetainedNewerData = errors.New("this item uses data from a newer WalnutCMS release")

// DatabaseAheadOfRuntime reports whether a newer release has applied
// migrations this build does not know, which is the case after a rollback.
func DatabaseAheadOfRuntime(db *gorm.DB) (bool, error) {
	expected, err := ExpectedMigrationVersion()
	if err != nil {
		return false, err
	}
	var version uint
	if err := db.Raw("SELECT version FROM schema_migrations LIMIT 1").Scan(&version).Error; err != nil {
		return false, err
	}
	return version > expected, nil
}

// RequireCompleteSchemaKnowledge is for the few operations whose safety check
// is an inventory of related data, such as deleting a site only when it is
// empty. After a rollback this build cannot see data kept in tables that newer
// releases added, so such operations wait until the newer release returns.
func RequireCompleteSchemaKnowledge(db *gorm.DB) error {
	ahead, err := DatabaseAheadOfRuntime(db)
	if err != nil {
		return err
	}
	if ahead {
		return apperror.Conflictf("%w: this operation cannot check all related data while an older release is running; upgrade first", ErrRetainedNewerData)
	}
	return nil
}

// RequireRewritableTables guards operations that delete and recreate rows,
// such as replacing workflow stages. After a rollback, recreating a row resets
// any column a newer release added, so the operation is refused only when one
// of these tables actually has such columns. It is a no-op when this build
// knows the whole schema.
func RequireRewritableTables(db *gorm.DB, models ...interface{}) error {
	ahead, err := DatabaseAheadOfRuntime(db)
	if err != nil || !ahead {
		return err
	}
	for _, model := range models {
		statement := &gorm.Statement{DB: db}
		if err := statement.Parse(model); err != nil {
			return err
		}
		known := make(map[string]bool, len(statement.Schema.DBNames))
		for _, name := range statement.Schema.DBNames {
			known[name] = true
		}
		columns, err := db.Migrator().ColumnTypes(model)
		if err != nil {
			return err
		}
		var unknown []string
		for _, column := range columns {
			if !known[column.Name()] {
				unknown = append(unknown, column.Name())
			}
		}
		if len(unknown) != 0 {
			sort.Strings(unknown)
			return apperror.Conflictf("%w: %s has columns this release does not know (%s); upgrade to edit it",
				ErrRetainedNewerData, statement.Schema.Table, strings.Join(unknown, ", "))
		}
	}
	return nil
}
