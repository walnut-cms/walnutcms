package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCountMessages(t *testing.T) {
	message := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	for _, tc := range []struct {
		name, body string
		count      int
		refused    bool
	}{
		{name: "one message", body: message, count: 1},
		{name: "one message after white space", body: " \r\n\t" + message, count: 1},
		{name: "batch", body: "[" + message + "," + message + "]", count: 2},
		{name: "batch after white space", body: "\n [" + message + "]", count: 1},
		{name: "empty body", body: "", count: 1},
		{name: "batch over the limit", body: "[" + strings.Repeat(message+",", 500) + message + "]", count: callsPerMinute + 1},
		// A more lenient parser than this one must not see more messages.
		{name: "invalid JSON in a batch", body: "[{\"a\":\"\x01\"}," + message + "]", refused: true},
		{name: "unknown leading byte", body: "\v[" + message + "]", refused: true},
		{name: "not a message", body: `"text"`, refused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(tc.body))
			count, err := countMessages(req)
			if (err != nil) != tc.refused || count != tc.count {
				t.Fatalf("count = %d, %v; want %d, refused %v", count, err, tc.count, tc.refused)
			}
			if tc.refused {
				return
			}
			left, err := io.ReadAll(req.Body)
			if err != nil || strings.TrimSpace(string(left)) != strings.TrimSpace(tc.body) {
				t.Errorf("body left to read = %q, %v", left, err)
			}
		})
	}
}
