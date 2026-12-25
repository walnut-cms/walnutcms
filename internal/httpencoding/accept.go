// Package httpencoding reads HTTP content negotiation headers.
package httpencoding

import (
	"net/http"
	"strings"
)

// Accepts reports whether the request lists a content encoding. The response
// compression middleware removes encodings refused with q=0 first, so behind
// it a listed token means accepted.
func Accepts(r *http.Request, encoding string) bool {
	for _, item := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		name, _, _ := strings.Cut(item, ";")
		if strings.EqualFold(strings.TrimSpace(name), encoding) {
			return true
		}
	}
	return false
}
