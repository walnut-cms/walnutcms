// Package procenv builds environments for child processes the server starts.
// Children never inherit the server's environment: database URLs, signing
// keys, and provider credentials stay in the parent.
package procenv

import (
	"os"
	"runtime"
)

// Isolated returns the minimal variables a process needs to run on the host
// OS, plus extra. Host variables take precedence over extra so a caller can
// never redirect PATH or the temp directory.
func Isolated(extra map[string]string) []string {
	allowed := []string{"PATH", "HOME", "USERPROFILE", "TEMP", "TMP"}
	if runtime.GOOS == "windows" {
		allowed = append(allowed, "SystemRoot", "SYSTEMROOT", "WINDIR")
	}

	env := make([]string, 0, len(allowed)+len(extra))
	seen := map[string]struct{}{}
	for _, key := range allowed {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
			seen[key] = struct{}{}
		}
	}
	for key, value := range extra {
		if _, exists := seen[key]; exists {
			continue
		}
		env = append(env, key+"="+value)
	}
	return env
}
