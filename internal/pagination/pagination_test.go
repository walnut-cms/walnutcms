package pagination

import (
	"math"
	"net/url"
	"testing"
)

func TestPoliciesAreAlwaysBounded(t *testing.T) {
	for _, policy := range [][2]int{{20, 0}, {0, 0}, {200, 100}, {20, -1}, {20, 5}} {
		limit, offset := Normalize(math.MaxInt, -1, policy[0], policy[1])
		maximum := policy[1]
		if maximum <= 0 {
			maximum = MaxLimit
		}
		if limit < 1 || limit > maximum || offset != 0 {
			t.Fatalf("invalid normalized page: %d,%d", limit, offset)
		}
	}
	limit, offset := Parse(url.Values{"limit": {"999999999999999999999"}, "offset": {"999999999999999999999"}}, 20, 100)
	if limit != 20 || offset != 0 {
		t.Fatalf("overflow parsed as %d,%d", limit, offset)
	}
}

func TestHasMoreDoesNotOverflow(t *testing.T) {
	if HasMore(int64(math.MaxInt), 100, math.MaxInt) {
		t.Fatal("overflow reported another page")
	}
	if HasMore(120, 20, 100) || HasMore(5, 20, 100) {
		t.Fatal("reported a page past the end")
	}
	if !HasMore(121, 20, 100) {
		t.Fatal("missing next page")
	}
}
