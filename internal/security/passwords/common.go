package passwords

import (
	"bufio"
	"embed"
	"strings"
	"sync"
	"unicode"
)

//go:embed data/common-passwords-top10000.txt
var commonPasswordsFS embed.FS

var (
	commonOnce sync.Once
	commonSet  map[string]struct{}
)

func loadCommon() {
	commonOnce.Do(func() {
		commonSet = make(map[string]struct{}, 10000)
		f, err := commonPasswordsFS.Open("data/common-passwords-top10000.txt")
		if err != nil {
			return
		}
		defer f.Close()
		scanner := bufio.NewScanner(f)
		// Allow long lines; passwords in the list are short, but be safe.
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			commonSet[foldForBlocklist(line)] = struct{}{}
		}
	})
}

func foldForBlocklist(password string) string {
	return strings.Map(func(r rune) rune {
		return unicode.ToLower(r)
	}, password)
}

// IsCommon reports whether password appears in the vendored top-10k blocklist.
// Comparison uses case-folding only; hashing always uses the exact password bytes.
func IsCommon(password string) bool {
	loadCommon()
	if commonSet == nil {
		return false
	}
	_, ok := commonSet[foldForBlocklist(password)]
	return ok
}
