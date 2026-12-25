package migrations

// Compatibility describes whether releases that predate a migration can keep
// running after it has been applied. Rollback never reverses a migration, so
// this is what decides how far back an installation may roll.
type Compatibility int

const (
	// OlderReleasesCompatible means older releases keep reading and writing
	// correctly with this migration applied. Unlisted migrations have this
	// classification.
	OlderReleasesCompatible Compatibility = iota
	// BreaksOlderReleases means only releases that include this migration can
	// run after it has been applied. It raises the database's rollback floor.
	BreaksOlderReleases
)

// Review records a deliberate decision about a migration that the migration
// safety check flags (drops, renames, type changes, new NOT NULL or unique
// requirements, row deletion), or about any migration that changes data in a
// way older releases cannot handle.
type Review struct {
	Compatibility Compatibility
	// Reason explains why older releases are, or are not, affected.
	Reason string
}

// Reviews is keyed by the migration ID (its 14-digit timestamp prefix). Add an
// entry in the same change that adds the migration. Published entries, like
// published migrations, are immutable.
var Reviews = map[int64]Review{}

// BreaksOlderReleasesAt reports whether the migration raises the rollback floor.
func BreaksOlderReleasesAt(id int64) bool {
	review, found := Reviews[id]
	return found && review.Compatibility == BreaksOlderReleases
}
