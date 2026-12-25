package database

import (
	"errors"
	"strings"
)

// Migrations execute inside the coordinator's transaction. Reject top-level
// transaction control, including commands following semicolons or comments.
// Quoted function bodies may contain PL/pgSQL BEGIN/END normally.
func validateMigrationTransactionSQL(body []byte) error {
	sql := string(body)
	firstToken := true
	for i := 0; i < len(sql); {
		ch := sql[i]
		if strings.ContainsRune(" \t\n\r\f", rune(ch)) {
			i++
			continue
		}
		if strings.HasPrefix(sql[i:], "--") {
			if end := strings.IndexByte(sql[i:], '\n'); end >= 0 {
				i += end + 1
				continue
			}
			break
		}
		if strings.HasPrefix(sql[i:], "/*") {
			i += 2
			depth := 1
			for i < len(sql) && depth > 0 {
				switch {
				case strings.HasPrefix(sql[i:], "/*"):
					depth++
					i += 2
				case strings.HasPrefix(sql[i:], "*/"):
					depth--
					i += 2
				default:
					i++
				}
			}
			if depth > 0 {
				return errors.New("unterminated migration SQL comment")
			}
			continue
		}
		if ch == ';' {
			firstToken = true
			i++
			continue
		}
		if ch == '\'' || ch == '"' {
			// E'...' is the explicit PostgreSQL backslash-escaped form. The
			// execution connection uses standard_conforming_strings=on.
			escaped := ch == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e')
			i++
			closed := false
			for i < len(sql) {
				if escaped && sql[i] == '\\' {
					i += 2
					continue
				}
				if sql[i] == ch {
					i++
					if i < len(sql) && sql[i] == ch {
						i++
						continue
					}
					closed = true
					break
				}
				i++
			}
			if !closed {
				return errors.New("unterminated migration SQL literal")
			}
			firstToken = false
			continue
		}
		if ch == '$' {
			end := i + 1
			for end < len(sql) && (sql[end] == '_' || sql[end] >= 'a' && sql[end] <= 'z' || sql[end] >= 'A' && sql[end] <= 'Z' || end > i+1 && sql[end] >= '0' && sql[end] <= '9') {
				end++
			}
			if end < len(sql) && sql[end] == '$' {
				delimiter := sql[i : end+1]
				closing := strings.Index(sql[end+1:], delimiter)
				if closing < 0 {
					return errors.New("unterminated migration SQL function body")
				}
				i = end + 1 + closing + len(delimiter)
				firstToken = false
				continue
			}
		}
		start := i
		for i < len(sql) && (sql[i] == '_' || sql[i] >= 'a' && sql[i] <= 'z' || sql[i] >= 'A' && sql[i] <= 'Z') {
			i++
		}
		if firstToken && i > start {
			switch strings.ToUpper(sql[start:i]) {
			case "BEGIN", "START", "COMMIT", "ROLLBACK", "END", "ABORT", "PREPARE":
				return errors.New("migration SQL must not control its own transaction")
			case "SET", "RESET":
				// Keep execution settings fixed, including string literal parsing.
				// Migration-specific settings belong in the coordinator, not SQL.
				return errors.New("migration SQL must not change coordinator session settings")
			}
		}
		firstToken = false
		if i == start {
			i++
		}
	}
	return nil
}
