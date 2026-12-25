// Package pagination normalizes list limits for HTTP handlers and services.
package pagination

import (
	"net/url"
	"strconv"
)

const (
	DefaultLimit = 20
	MaxLimit     = 100
)

// Normalize uses the endpoint default for invalid or excessive limits. Every
// policy is bounded: an omitted maximum uses MaxLimit rather than disabling it.
func Normalize(limit, offset, defaultLimit, maxLimit int) (int, int) {
	if maxLimit <= 0 {
		maxLimit = MaxLimit
	}
	if defaultLimit <= 0 || defaultLimit > maxLimit {
		defaultLimit = min(DefaultLimit, maxLimit)
	}
	if limit <= 0 || limit > maxLimit {
		limit = defaultLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

func Parse(query url.Values, defaultLimit, maxLimit int) (int, int) {
	limit, err := strconv.Atoi(query.Get("limit"))
	if err != nil {
		limit = 0
	}
	offset, err := strconv.Atoi(query.Get("offset"))
	if err != nil {
		offset = 0
	}
	return Normalize(limit, offset, defaultLimit, maxLimit)
}

// HasMore avoids overflowing when an otherwise valid offset is near MaxInt.
func HasMore(total int64, limit, offset int) bool {
	return limit > 0 && offset >= 0 && int64(offset) < total && int64(limit) < total-int64(offset)
}
