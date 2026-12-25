package database

import (
	"regexp"
	"strings"
)

// MigrationSafetyFinding is a statement that can break releases older than the
// migration. Rollback keeps the schema as it is, so an older release must still
// read and write correctly afterwards, or the migration must be reviewed as
// breaking older releases.
type MigrationSafetyFinding struct {
	Statement string
	Reason    string
}

var (
	createdTablePattern = regexp.MustCompile(`^CREATE\s+(?:UNLOGGED\s+)?TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?(` + sqlIdentifier + `)`)
	alterTablePattern   = regexp.MustCompile(`^ALTER\s+TABLE\s+(?:IF\s+EXISTS\s+)?(?:ONLY\s+)?(` + sqlIdentifier + `)\s+(.*)$`)
	uniqueIndexPattern  = regexp.MustCompile(`^CREATE\s+UNIQUE\s+INDEX\s+.*?\bON\s+(?:ONLY\s+)?(` + sqlIdentifier + `)`)
	dropObjectPattern   = regexp.MustCompile(`^DROP\s+(TABLE|VIEW|MATERIALIZED\s+VIEW|FUNCTION|PROCEDURE|TYPE|SCHEMA|SEQUENCE|TRIGGER)\b`)
	deleteRowsPattern   = regexp.MustCompile(`^(?:DELETE\s+FROM|TRUNCATE)\b`)
	alterTypePattern    = regexp.MustCompile(`^ALTER\s+TYPE\s+\S+\s+(?:RENAME|DROP)\b`)
	renameTablePattern  = regexp.MustCompile(`^RENAME\b`)
	dropColumnPattern   = regexp.MustCompile(`^DROP\s+(?:COLUMN\s+)?(?:IF\s+EXISTS\s+)?"?[A-Za-z_]`)
	dropConstraint      = regexp.MustCompile(`^DROP\s+CONSTRAINT\b`)
	changeTypePattern   = regexp.MustCompile(`^ALTER\s+(?:COLUMN\s+)?\S+\s+(?:SET\s+DATA\s+)?TYPE\b`)
	setNotNullPattern   = regexp.MustCompile(`^ALTER\s+(?:COLUMN\s+)?\S+\s+SET\s+NOT\s+NULL\b`)
	addColumnPattern    = regexp.MustCompile(`^ADD\s+(?:COLUMN\s+)?(?:IF\s+NOT\s+EXISTS\s+)?`)
	addConstraint       = regexp.MustCompile(`^ADD\s+(?:CONSTRAINT\s+\S+\s+)?(CHECK|FOREIGN\s+KEY|UNIQUE|PRIMARY\s+KEY|EXCLUDE)\b`)
	notNullPattern      = regexp.MustCompile(`\bNOT\s+NULL\b`)
	defaultPattern      = regexp.MustCompile(`\bDEFAULT\b|\bGENERATED\b`)
)

const sqlIdentifier = `(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*)(?:\.(?:"[^"]+"|[A-Za-z_][A-Za-z0-9_$]*))?`

// LintMigrationSQL reports statements that can break older releases. Changes
// to tables created by the same migration are ignored, because no older
// release can know those tables.
func LintMigrationSQL(body []byte) []MigrationSafetyFinding {
	statements := migrationStatements(string(body))
	created := map[string]bool{}
	for _, statement := range statements {
		if match := createdTablePattern.FindStringSubmatch(strings.ToUpper(statement)); match != nil {
			created[normalizeSQLIdentifier(match[1])] = true
		}
	}
	var findings []MigrationSafetyFinding
	report := func(statement, reason string) {
		findings = append(findings, MigrationSafetyFinding{Statement: statement, Reason: reason})
	}
	for _, statement := range statements {
		upper := strings.ToUpper(statement)
		switch {
		case dropObjectPattern.MatchString(upper):
			report(statement, "drops an object older releases may use")
		case deleteRowsPattern.MatchString(upper):
			report(statement, "deletes rows")
		case alterTypePattern.MatchString(upper):
			report(statement, "renames or removes an enum value")
		case uniqueIndexPattern.MatchString(upper):
			table := uniqueIndexPattern.FindStringSubmatch(upper)[1]
			if !created[normalizeSQLIdentifier(table)] {
				report(statement, "adds a uniqueness requirement older writers do not enforce")
			}
		case alterTablePattern.MatchString(upper):
			match := alterTablePattern.FindStringSubmatch(upper)
			if created[normalizeSQLIdentifier(match[1])] {
				continue
			}
			for _, action := range splitTopLevel(match[2], ',') {
				if reason := unsafeAlterAction(strings.TrimSpace(action)); reason != "" {
					report(statement, reason)
				}
			}
		}
	}
	return findings
}

func unsafeAlterAction(action string) string {
	switch {
	case renameTablePattern.MatchString(action):
		return "renames a table, column, or constraint"
	case dropConstraint.MatchString(action):
		return ""
	case dropColumnPattern.MatchString(action):
		return "drops a column older releases may read or write"
	case changeTypePattern.MatchString(action):
		return "changes a column type"
	case setNotNullPattern.MatchString(action):
		return "makes an existing column required"
	case addConstraint.MatchString(action):
		return "adds a constraint older writers do not satisfy"
	case addColumnPattern.MatchString(action):
		if notNullPattern.MatchString(action) && !defaultPattern.MatchString(action) {
			return "adds a required column without a default, so older inserts fail"
		}
	}
	return ""
}

func normalizeSQLIdentifier(identifier string) string {
	identifier = strings.ReplaceAll(identifier, `"`, "")
	return strings.TrimPrefix(identifier, "PUBLIC.")
}

// migrationStatements removes comments, blanks the contents of string and
// dollar-quoted literals so their text cannot match a rule, and splits on
// top-level semicolons.
func migrationStatements(sql string) []string {
	var builder strings.Builder
	for i := 0; i < len(sql); {
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				i = len(sql)
				continue
			}
			i += end
		case strings.HasPrefix(sql[i:], "/*"):
			depth := 0
			for i < len(sql) {
				if strings.HasPrefix(sql[i:], "/*") {
					depth++
					i += 2
				} else if strings.HasPrefix(sql[i:], "*/") {
					depth--
					i += 2
					if depth == 0 {
						break
					}
				} else {
					i++
				}
			}
			builder.WriteByte(' ')
		case sql[i] == '\'':
			i++
			for i < len(sql) {
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' {
						i += 2
						continue
					}
					break
				}
				i++
			}
			i++
			builder.WriteString("''")
		case sql[i] == '"':
			end := strings.IndexByte(sql[i+1:], '"')
			if end < 0 {
				builder.WriteString(sql[i:])
				i = len(sql)
				continue
			}
			builder.WriteString(sql[i : i+end+2])
			i += end + 2
		case sql[i] == '$':
			end := i + 1
			for end < len(sql) && (sql[end] == '_' || sql[end] >= 'a' && sql[end] <= 'z' || sql[end] >= 'A' && sql[end] <= 'Z' || end > i+1 && sql[end] >= '0' && sql[end] <= '9') {
				end++
			}
			if end < len(sql) && sql[end] == '$' {
				delimiter := sql[i : end+1]
				closing := strings.Index(sql[end+1:], delimiter)
				if closing < 0 {
					i = len(sql)
					continue
				}
				i = end + 1 + closing + len(delimiter)
				builder.WriteString("''")
				continue
			}
			builder.WriteByte(sql[i])
			i++
		default:
			builder.WriteByte(sql[i])
			i++
		}
	}
	var statements []string
	for _, statement := range splitTopLevel(builder.String(), ';') {
		if statement = strings.Join(strings.Fields(statement), " "); statement != "" {
			statements = append(statements, statement)
		}
	}
	return statements
}

func splitTopLevel(value string, separator byte) []string {
	var parts []string
	depth, start := 0, 0
	inIdentifier := false
	for i := 0; i < len(value); i++ {
		switch {
		case value[i] == '"':
			inIdentifier = !inIdentifier
		case inIdentifier:
		case value[i] == '(':
			depth++
		case value[i] == ')':
			depth--
		case value[i] == separator && depth == 0:
			parts = append(parts, value[start:i])
			start = i + 1
		}
	}
	return append(parts, value[start:])
}
