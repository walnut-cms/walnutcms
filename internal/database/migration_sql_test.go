package database

import "testing"

func TestMigrationCannotEscapeCoordinatorTransaction(t *testing.T) {
	for _, body := range []string{
		"BEGIN; SELECT 1", "SELECT 1;COMMIT; SELECT 2", "SELECT 1; -- comment\nEND WORK",
		"/* outer /* nested */ comment */ START TRANSACTION", "SELECT 1; /*comment*/ PREPARE TRANSACTION 'x'",
		`SELECT ';', E'escaped\'quote'; ABORT`, "SET standard_conforming_strings=off",
		"DO $$BEGIN PERFORM 1; END$$; COMMIT", "SELECT 'unterminated", "/* unterminated",
	} {
		if err := validateMigrationTransactionSQL([]byte(body)); err == nil {
			t.Errorf("unsafe or ambiguous SQL accepted: %s", body)
		}
	}
	for _, body := range []string{
		"ALTER TABLE content ADD COLUMN seo text; -- COMMIT",
		"CREATE FUNCTION sample() RETURNS void AS $body$ BEGIN PERFORM 1; END; $body$ LANGUAGE plpgsql;",
		"UPDATE content SET title='COMMIT; it''s a title'; /* END; */ SELECT 1;",
		`SELECT E'escaped\'quote;COMMIT;', "END" FROM content;`,
	} {
		if err := validateMigrationTransactionSQL([]byte(body)); err != nil {
			t.Errorf("ordinary generated SQL rejected: %s: %v", body, err)
		}
	}
}
