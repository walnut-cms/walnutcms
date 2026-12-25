package admin

import (
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/pagination"
)

func TestPaginationEndpointPolicies(t *testing.T) {
	for _, policy := range []struct {
		name                   string
		defaultLimit, maxLimit int
	}{
		{"assets", 50, 1000}, {"forms", 20, 100}, {"audit", 50, 200}, {"webhooks", 20, 100}, {"content", 20, 100}, {"backups", 20, 100}, {"public_content", 10, 100},
	} {
		t.Run(policy.name, func(t *testing.T) {
			for _, tc := range []struct {
				query         string
				limit, offset int
			}{
				{"", policy.defaultLimit, 0}, {"?limit=invalid&offset=invalid", policy.defaultLimit, 0},
				{"?limit=0&offset=-1", policy.defaultLimit, 0}, {"?limit=-1", policy.defaultLimit, 0},
				{"?limit=12&offset=3", 12, 3},
				{"?limit=999999999999999999999999&offset=999999999999999999999999", policy.defaultLimit, 0},
			} {
				limit, offset := pagination.Parse(httptest.NewRequest("GET", "/"+tc.query, nil).URL.Query(), policy.defaultLimit, policy.maxLimit)
				if limit != tc.limit || offset != tc.offset {
					t.Fatalf("%s: got %d,%d want %d,%d", tc.query, limit, offset, tc.limit, tc.offset)
				}
			}
			if policy.maxLimit > 0 {
				limit, _ := pagination.Parse(httptest.NewRequest("GET", "/?limit="+strconv.Itoa(policy.maxLimit), nil).URL.Query(), policy.defaultLimit, policy.maxLimit)
				if limit != policy.maxLimit {
					t.Fatalf("maximum limit rejected: got %d", limit)
				}
			}
			want := policy.defaultLimit
			limit, _ := pagination.Parse(httptest.NewRequest("GET", "/?limit=1001", nil).URL.Query(), policy.defaultLimit, policy.maxLimit)
			if limit != want {
				t.Fatalf("over-limit policy: got %d want %d", limit, want)
			}
		})
	}
}
