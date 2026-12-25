package middleware

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGraphQLInspectionReusesBodyAndClassification(t *testing.T) {
	for _, tc := range []struct {
		query          string
		mutation, form bool
	}{
		{`{"query":"query A { publicContent(typeKey: \"a\") { total } }","operationName":"A"}`, false, false},
		{`{"query":"mutation M { ...F } fragment F on Mutation { alias: submitForm(formId: \"a\", payload: {}) { id } }"}`, true, true},
		{`{"query":"broken"}`, true, false},
		{`not json`, true, false},
	} {
		request := httptest.NewRequest("POST", "/graphql", strings.NewReader(tc.query))
		handler := InspectGraphQL(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			first := inspectGraphQLRequest(r)
			body, err := io.ReadAll(r.Body)
			if err != nil || string(body) != tc.query {
				t.Fatal("body not preserved")
			}
			second := inspectGraphQLRequest(r) // succeeds even after downstream consumed body
			if first != second || first.IsMutation != tc.mutation || (first.SubmitForms > 0) != tc.form {
				t.Fatalf("inspection: %+v", first)
			}
		}))
		handler.ServeHTTP(httptest.NewRecorder(), request)
	}
}

func TestCompressionPreservesVaryAndWeakValidator(t *testing.T) {
	payload := strings.Repeat("compressible response ", 100)
	handler := CompressResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add("Vary", "Authorization, Cookie")
		w.Header().Set("ETag", `W/"content"`)
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("If-None-Match") == `W/"content"` {
			w.WriteHeader(304)
			return
		}
		io.WriteString(w, payload)
	}))
	server := httptest.NewServer(handler)
	defer server.Close()
	client := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	defer client.CloseIdleConnections()
	for _, encoded := range []bool{false, true} {
		request, _ := http.NewRequest("GET", server.URL, nil)
		if encoded {
			request.Header.Set("Accept-Encoding", "gzip")
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		result, err := io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if encoded {
			reader, err := gzip.NewReader(bytes.NewReader(result))
			if err != nil {
				t.Fatal(err)
			}
			result, err = io.ReadAll(reader)
			reader.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
		if string(result) != payload {
			t.Fatal("body differs")
		}
		vary := strings.Join(response.Header.Values("Vary"), ",")
		if !strings.Contains(vary, "Authorization") || !strings.Contains(vary, "Accept-Encoding") {
			t.Fatal(vary)
		}
		request.Header.Set("If-None-Match", response.Header.Get("ETag"))
		response, err = client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		result, err = io.ReadAll(response.Body)
		response.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 304 || len(result) != 0 {
			t.Fatal("invalid conditional response")
		}
	}

}

func BenchmarkResponseCacheConcurrent(b *testing.B) {
	for _, workload := range []string{"hit", "miss", "invalidate"} {
		b.Run(workload, func(b *testing.B) {
			cache := NewCacheMiddleware()
			for i := range 1000 {
				cache.set(fmt.Sprintf("graphql:site:%d", i), &CacheEntry{Body: []byte("response")}, time.Hour)
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				i := 0
				for pb.Next() {
					i++
					switch workload {
					case "hit":
						cache.get("graphql:site:1")
					case "miss":
						cache.get("absent")
					case "invalidate":
						if i%100 == 0 {
							cache.set("graphql:site:1", &CacheEntry{Body: []byte("response")}, time.Hour)
							cache.InvalidateForSite("site")
						} else {
							cache.get("graphql:site:1")
						}
					}
				}
			})
		})
	}
}
func BenchmarkRateLimiterConcurrent(b *testing.B) {
	limiter := newRateLimiter(b.N+1, time.Minute)
	now := time.Now()
	limiter.lastSweep = now
	for i := range defaultMaxKeys {
		limiter.allow(fmt.Sprint(i), now)
	}
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			limiter.allow("1", now)
		}
	})
}
func BenchmarkRateLimiterSweep(b *testing.B) {
	limiter := newRateLimiter(b.N+1, time.Minute)
	now := time.Now()
	for i := range defaultMaxKeys {
		limiter.counters[fmt.Sprint(i)] = &windowCounter{windowStart: now}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		limiter.mu.Lock()
		limiter.sweepExpired(now)
		limiter.mu.Unlock()
	}
}

func TestCompressionHonorsDisabledEncoding(t *testing.T) {
	handler := CompressResponses(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	}))
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Encoding", "gzip;q=0, deflate;q=0")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	if w.Header().Get("Content-Encoding") != "" || w.Body.String() != `{"ok":true}` {
		t.Fatal("disabled encoding used")
	}
}
