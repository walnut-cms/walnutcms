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
var Reviews = map[int64]Review{
	20261226174219: {Compatibility: OlderReleasesCompatible, Reason: "the email kind check is replaced by one that allows two more kinds, so every kind older releases write stays valid"},
	20261227180520: {Compatibility: OlderReleasesCompatible, Reason: "older releases always set user_id and never site_id, so what they queue satisfies the owner check, and the kind check only allows two more kinds"},
	20261229123506: {Compatibility: OlderReleasesCompatible, Reason: "only undoes what 20261227180520 added to email_outbox_messages, which no release used, and moves site email to a table older releases never read"},
}

// BreaksOlderReleasesAt reports whether the migration raises the rollback floor.
func BreaksOlderReleasesAt(id int64) bool {
	review, found := Reviews[id]
	return found && review.Compatibility == BreaksOlderReleases
}
