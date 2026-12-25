package releaseversion

import (
	"slices"
	"testing"
)

func TestVersionPrecedence(t *testing.T) {
	ascending := []string{
		"v1.0.0-alpha.2", "v1.0.0-beta.1", "v1.0.0-beta.2", "v1.0.0-beta.10", "v1.0.0-rc.1",
		"v1.0.0", "v1.0.1-beta.1", "v1.0.1", "v1.10.0", "v2.0.0-alpha.1",
	}
	shuffled := slices.Clone(ascending)
	slices.Reverse(shuffled)
	slices.SortFunc(shuffled, func(left, right string) int {
		order, err := Compare(left, right)
		if err != nil {
			t.Fatal(err)
		}
		return order
	})
	if !slices.Equal(shuffled, ascending) {
		t.Fatalf("order = %v, want %v", shuffled, ascending)
	}
	if order, err := Compare("v1.0.0-beta.1", "1.0.0-beta.1"); err != nil || order != 0 {
		t.Fatalf("equal versions compared as %d, %v", order, err)
	}
	for _, invalid := range []string{"v1.0", "v1.0.0-beta", "v1.0.0-beta.01", "v1.0.0-nightly.1", "v1.0.0+build", "dev"} {
		if _, err := Parse(invalid); err == nil {
			t.Errorf("Parse accepted %q", invalid)
		}
	}
}
