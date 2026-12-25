package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/walnut-cms/walnutcms/sidecars/migration/cmsclient"
	"github.com/walnut-cms/walnutcms/sidecars/migration/state"
	"github.com/walnut-cms/walnutcms/sidecars/wordpress/wxr"
)

// fakeCMS records what the sidecar sends and behaves idempotently via an
// in-memory ledger keyed by (kind, external_id) — mirroring the real
// import_refs semantics enough to verify the pipeline end to end.
type fakeCMS struct {
	mu sync.Mutex

	terms       map[string]string // external_id -> term_id
	entries     map[string]string // external_id -> entry_id
	assets      map[string]string // external_id -> asset_id
	mediaServed int
	entryCalls  int
	failEntries bool // persistent entry-endpoint failure (survives client retries)

	server *httptest.Server
}

func newFakeCMS() *fakeCMS {
	f := &fakeCMS{
		terms:   map[string]string{},
		entries: map[string]string{},
		assets:  map[string]string{},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/plugin/v1/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		writeData(w, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("/api/plugin/v1/site-1/import/terms:batch", f.handleTerms)
	mux.HandleFunc("/api/plugin/v1/site-1/import/entries:batch", f.handleEntries)
	mux.HandleFunc("/api/plugin/v1/site-1/import/assets", f.handleAsset)
	mux.HandleFunc("/api/plugin/v1/site-1/limits", func(w http.ResponseWriter, r *http.Request) {
		writeData(w, map[string]interface{}{"asset_upload_max_bytes": 50 << 20})
	})
	// Media host: any path under /wp-content serves bytes.
	mux.HandleFunc("/wp-content/", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.mediaServed++
		f.mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write([]byte("\xff\xd8\xff\xe0fake-jpeg-bytes"))
	})

	f.server = httptest.NewServer(mux)
	return f
}

func (f *fakeCMS) close() { f.server.Close() }

func writeData(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"data": data})
}

func (f *fakeCMS) handleTerms(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Taxonomy string `json:"taxonomy"`
		Terms    []struct {
			ExternalID string `json:"external_id"`
		} `json:"terms"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	f.mu.Lock()
	defer f.mu.Unlock()

	results := make([]cmsclient.TermResult, 0, len(req.Terms))
	for _, term := range req.Terms {
		id, exists := f.terms[term.ExternalID]
		action := "created"
		if exists {
			action = "unchanged"
		} else {
			id = "term-" + term.ExternalID
			f.terms[term.ExternalID] = id
		}
		results = append(results, cmsclient.TermResult{ExternalID: term.ExternalID, TermID: id, Action: action})
	}
	writeData(w, map[string]interface{}{"results": results})
}

func (f *fakeCMS) handleEntries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entries []struct {
			ExternalID string `json:"external_id"`
			Slug       string `json:"slug"`
		} `json:"entries"`
	}
	json.NewDecoder(r.Body).Decode(&req)

	f.mu.Lock()
	defer f.mu.Unlock()

	f.entryCalls++
	if f.failEntries {
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"error": map[string]string{"code": "internal", "message": "simulated failure"},
		})
		return
	}

	results := make([]cmsclient.EntryResult, 0, len(req.Entries))
	for _, entry := range req.Entries {
		id, exists := f.entries[entry.ExternalID]
		action := "created"
		if exists {
			action = "unchanged"
		} else {
			id = "entry-" + entry.ExternalID
			f.entries[entry.ExternalID] = id
		}
		results = append(results, cmsclient.EntryResult{
			ExternalID: entry.ExternalID, EntryID: id, Slug: entry.Slug, Action: action,
		})
	}
	writeData(w, map[string]interface{}{"results": results})
}

func (f *fakeCMS) handleAsset(w http.ResponseWriter, r *http.Request) {
	r.ParseMultipartForm(32 << 20)
	externalID := r.FormValue("external_id")

	f.mu.Lock()
	defer f.mu.Unlock()

	id, exists := f.assets[externalID]
	action := "created"
	if exists {
		action = "unchanged"
	} else {
		id = "asset-" + fmt.Sprint(len(f.assets)+1)
		f.assets[externalID] = id
	}
	writeData(w, cmsclient.AssetResult{
		AssetID: id,
		URL:     f.server.URL + "/cdn/" + id + ".jpg",
		Action:  action,
	})
}

func makeConfig(fake *fakeCMS, store *state.Store) Config {
	return Config{
		Source: wxr.New([]string{"../../wordpress/wxr/testdata/sample.xml"}, false),
		Client: cmsclient.New(fake.server.URL, "cmsp_test", "site-1"),
		Store:  store,
		// Media URLs in the fixture point at old.example.com; redirect them at
		// the fake server so downloads actually resolve.
		MediaBaseURL: fake.server.URL,
		Concurrency:  4,
		MediaHTTP:    fake.server.Client(),
	}
}

// runOnce mimics one CLI invocation: open the state file, run, close it. The
// close matters — bbolt holds an exclusive lock, so a resumed run must wait
// for the previous one's file handle to be released.
func runOnce(t *testing.T, fake *fakeCMS, statePath string) error {
	t.Helper()
	store, err := state.Open(statePath)
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	defer store.Close()
	return New(makeConfig(fake, store), &Progress{}).Run(context.Background())
}

func TestPipelineEndToEnd(t *testing.T) {
	fake := newFakeCMS()
	defer fake.close()

	statePath := t.TempDir() + "/state.db"
	if err := runOnce(t, fake, statePath); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if len(fake.terms) != 3 {
		t.Errorf("terms imported = %d, want 3", len(fake.terms))
	}
	if len(fake.entries) != 3 {
		t.Errorf("entries imported = %d, want 3 (%v)", len(fake.entries), fake.entries)
	}
	// Media: inline a.jpg + featured.jpg (the attachment for thumbnail 99).
	if len(fake.assets) != 2 {
		t.Errorf("assets uploaded = %d, want 2 (%v)", len(fake.assets), fake.assets)
	}

	store, err := state.Open(statePath)
	if err != nil {
		t.Fatalf("reopen state: %v", err)
	}
	defer store.Close()
	counts, _ := store.CountItems()
	if counts[state.StatusDone]+counts[state.StatusWarn] != 3 {
		t.Errorf("completed items = %v, want 3 done/warn", counts)
	}
}

func TestPipelineIdempotentRerun(t *testing.T) {
	fake := newFakeCMS()
	defer fake.close()
	statePath := t.TempDir() + "/state.db"

	if err := runOnce(t, fake, statePath); err != nil {
		t.Fatalf("first run: %v", err)
	}
	mediaAfterFirst := fake.mediaServed
	entryCallsAfterFirst := fake.entryCalls

	// Second run with the SAME state file: every item already done, so no new
	// media downloads and no entry batch calls.
	if err := runOnce(t, fake, statePath); err != nil {
		t.Fatalf("second run: %v", err)
	}

	if fake.mediaServed != mediaAfterFirst {
		t.Errorf("media re-downloaded on rerun: %d -> %d", mediaAfterFirst, fake.mediaServed)
	}
	if fake.entryCalls != entryCallsAfterFirst {
		t.Errorf("entries re-pushed on rerun: %d -> %d", entryCallsAfterFirst, fake.entryCalls)
	}
	if len(fake.entries) != 3 {
		t.Errorf("entries after rerun = %d, want 3 (no duplicates)", len(fake.entries))
	}
}

func TestPipelineResumeAfterFailure(t *testing.T) {
	fake := newFakeCMS()
	defer fake.close()
	fake.failEntries = true // entries endpoint is down for the first run
	statePath := t.TempDir() + "/state.db"

	// First run fails on the entry batch (terms + media already succeeded and
	// are checkpointed).
	if err := runOnce(t, fake, statePath); err == nil {
		t.Fatal("expected first run to fail on entry batch")
	}
	if len(fake.entries) != 0 {
		t.Errorf("no entries should be committed after failed batch, got %d", len(fake.entries))
	}
	if len(fake.terms) != 3 {
		t.Errorf("terms should already be committed, got %d", len(fake.terms))
	}
	mediaAfterFail := fake.mediaServed

	// Resume with the entries endpoint recovered: terms skipped (already done),
	// media skipped (cached), the failed posts retried successfully.
	fake.failEntries = false
	if err := runOnce(t, fake, statePath); err != nil {
		t.Fatalf("resume run: %v", err)
	}
	if len(fake.entries) != 3 {
		t.Errorf("entries after resume = %d, want 3", len(fake.entries))
	}
	if fake.mediaServed != mediaAfterFail {
		t.Errorf("media re-downloaded on resume: %d -> %d", mediaAfterFail, fake.mediaServed)
	}
}

func TestFingerprintMediaURLRewrite(t *testing.T) {
	fake := newFakeCMS()
	defer fake.close()
	store, err := state.Open(t.TempDir() + "/state.db")
	if err != nil {
		t.Fatalf("open state: %v", err)
	}
	defer store.Close()
	runner := New(makeConfig(fake, store), &Progress{})
	// The source learns the site's hosts while scanning.
	if err := runner.cfg.Source.Scan(context.Background(), &indexSink{runner: runner}); err != nil {
		t.Fatalf("scan: %v", err)
	}

	// The fixture's inline image is https://old.example.com/wp-content/uploads/a.jpg.
	rewritten := runner.media.rewriteMediaURL("https://old.example.com/wp-content/uploads/a.jpg")
	if !strings.HasPrefix(rewritten, fake.server.URL) {
		t.Errorf("rewrite did not swap host: %s", rewritten)
	}
	if !strings.HasSuffix(rewritten, "/wp-content/uploads/a.jpg") {
		t.Errorf("rewrite lost the path: %s", rewritten)
	}
	if got := runner.media.rewriteMediaURL("/wp-content/uploads/b.jpg"); got != fake.server.URL+"/wp-content/uploads/b.jpg" {
		t.Errorf("relative URL not resolved against the base: %s", got)
	}

	// Images hosted elsewhere keep their own host.
	external := "https://images.example.net/photo.jpg"
	if got := runner.media.rewriteMediaURL(external); got != external {
		t.Errorf("third-party URL rewritten: %s", got)
	}
}

func TestResolveAuthorFallsBackToDefault(t *testing.T) {
	runner := New(Config{
		AuthorMap:     map[string]string{"jdoe": "jane@example.com"},
		DefaultAuthor: "editor@example.com",
	}, &Progress{})
	if author, fallback := runner.resolveAuthor("jdoe"); author != "jane@example.com" || fallback != "editor@example.com" {
		t.Errorf("mapped author = %q, fallback %q", author, fallback)
	}
	if author, fallback := runner.resolveAuthor("someone"); author != "editor@example.com" || fallback != "" {
		t.Errorf("unmapped author = %q, fallback %q", author, fallback)
	}
}
