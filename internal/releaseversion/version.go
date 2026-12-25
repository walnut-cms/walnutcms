// Package releaseversion is the one definition of which release versions exist, how
// they are ordered and which channel they belong to.
package releaseversion

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Release channels. The stable channel offers stable releases only. The beta
// channel offers the newest release of either kind, so a beta installation
// moves to the stable release that supersedes it.
const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"
)

// versionPattern accepts the only release tags the pipeline publishes:
// vMAJOR.MINOR.PATCH with an optional -alpha.N, -beta.N or -rc.N. Release
// scripts use the same grammar (scripts/release_lib.sh).
var versionPattern = regexp.MustCompile(`^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$`)

// Version is a parsed release version. Stage is empty for stable releases.
type Version struct {
	Core        [3]uint64
	Stage       string
	StageNumber uint64
}

func Parse(raw string) (Version, error) {
	matches := versionPattern.FindStringSubmatch(strings.TrimSpace(raw))
	if matches == nil {
		return Version{}, fmt.Errorf("%q is not a release version", raw)
	}
	var result Version
	for i := range result.Core {
		value, err := strconv.ParseUint(matches[i+1], 10, 64)
		if err != nil {
			return Version{}, err
		}
		result.Core[i] = value
	}
	if result.Stage = matches[4]; result.Stage != "" {
		value, err := strconv.ParseUint(matches[5], 10, 64)
		if err != nil {
			return Version{}, err
		}
		result.StageNumber = value
	}
	return result, nil
}

// Compare orders releases by semantic version precedence, so a stable
// release is newer than its own pre-releases.
func Compare(left, right string) (int, error) {
	l, err := Parse(left)
	if err != nil {
		return 0, err
	}
	r, err := Parse(right)
	if err != nil {
		return 0, err
	}
	for i := range l.Core {
		if order := cmp.Compare(l.Core[i], r.Core[i]); order != 0 {
			return order, nil
		}
	}
	if l.Stage == "" || r.Stage == "" {
		// An empty stage sorts first alphabetically but is the newer release.
		return -cmp.Compare(l.Stage, r.Stage), nil
	}
	// The stage names are in alphabetical order: alpha, beta, rc.
	return cmp.Or(cmp.Compare(l.Stage, r.Stage), cmp.Compare(l.StageNumber, r.StageNumber)), nil
}

// Channel returns the channel a version is published on, which is also
// the channel an installation running it follows.
func Channel(version string) string {
	if parsed, err := Parse(version); err == nil && parsed.Stage != "" {
		return ChannelBeta
	}
	return ChannelStable
}
