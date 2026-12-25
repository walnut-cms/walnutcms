// Package migrationcli provides the input handling and run/serve driver shared
// by the migration sidecar commands.
package migrationcli

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"sort"
	"strings"
)

type StringList []string

func (s *StringList) String() string         { return strings.Join(*s, ",") }
func (s *StringList) Set(value string) error { *s = append(*s, value); return nil }

// ParseAuthorMap optionally folds source author keys (Ghost email addresses).
func ParseAuthorMap(raw string, lowercaseKeys bool) map[string]string {
	result := map[string]string{}
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		if lowercaseKeys {
			key = strings.ToLower(key)
		}
		result[key] = strings.TrimSpace(parts[1])
	}
	return result
}

func CanonicalAuthorMap(values map[string]string) string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	pairs := make([]string, 0, len(keys))
	for _, key := range keys {
		pairs = append(pairs, key+"="+values[key])
	}
	return strings.Join(pairs, ",")
}

// HashFile streams an export without retaining it in memory.
func HashFile(path string) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", 0, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(hash.Sum(nil)), info.Size(), nil
}
