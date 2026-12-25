package request

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type testBody struct {
	Name string `json:"name"`
}

func TestJSONContract(t *testing.T) {
	for _, tc := range []struct {
		name, body       string
		optional, strict bool
		status           int
	}{
		{"object", `{"name":"valid"}`, false, false, 200},
		{"whitespace", "{\"name\":\"valid\"} \n\t", false, false, 200},
		{"empty required", "", false, false, 400},
		{"empty optional", " \n", true, false, 200},
		{"malformed optional", `{"name":`, true, false, 400},
		{"null required", "null", false, false, 400},
		{"null optional", "null", true, false, 400},
		{"wrong type", `[]`, false, false, 400},
		{"wrong field type", `{"name":42}`, false, false, 400},
		{"second value", `{"name":"valid"}{}`, false, false, 400},
		{"trailing garbage", `{"name":"valid"}x`, false, false, 400},
		{"unknown allowed", `{"name":"valid","extra":true}`, false, false, 200},
		{"unknown strict", `{"name":"valid","extra":true}`, false, true, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/", strings.NewReader(tc.body))
			w := httptest.NewRecorder()
			value := testBody{Name: "unchanged"}
			ok := decodeJSON(w, r, &value, tc.optional, tc.strict)
			if ok != (tc.status == 200) || w.Code != tc.status {
				t.Fatalf("ok=%v status=%d body=%s", ok, w.Code, w.Body.String())
			}
			if !ok && value.Name != "unchanged" {
				t.Fatal("invalid request mutated destination")
			}
		})
	}
}

func TestJSONBodyLimitIncludesTrailingData(t *testing.T) {
	for _, body := range []string{`{"name":"too long"}`, `{}                    `} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.ContentLength = -1 // Exercise streamed/chunked bodies, not the header check.
		w := httptest.NewRecorder()
		r.Body = http.MaxBytesReader(w, r.Body, 8)
		var value testBody
		if DecodeJSON(w, r, &value) || w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("expected 413, got %d: %s", w.Code, w.Body.String())
		}
	}
}

func TestJSONArrayAndNilBody(t *testing.T) {
	w := httptest.NewRecorder()
	var values []testBody
	if !DecodeJSON(w, httptest.NewRequest("PUT", "/", strings.NewReader(`[{"name":"workflow"}]`)), &values) || len(values) != 1 {
		t.Fatal("valid array rejected")
	}
	r := httptest.NewRequest("POST", "/", nil)
	r.Body = nil
	var value testBody
	if !DecodeOptionalJSON(w, r, &value) {
		t.Fatal("optional nil body rejected")
	}
	if DecodeJSON(w, r, &value) {
		t.Fatal("required nil body accepted")
	}
}
