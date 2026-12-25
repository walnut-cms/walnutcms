package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/walnut-cms/walnutcms/internal/middleware"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

func TestContentDashboardAndVersionSummaries(t *testing.T) {
	env, fixtures := setupSeed(t)
	response := env.Request(t, http.MethodGet, "/api/admin/site-1/dashboard", nil, &fixtures.Author)
	if response.Code != 200 {
		t.Fatalf("dashboard: %d %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Data services.ContentDashboard `json:"data"`
	}
	testsupport.DecodeJSON(t, response, &envelope)
	var expected int64
	env.DB.Model(&models.ContentEntry{}).Where("site_id = ? AND is_archived = FALSE", fixtures.Site.ID).Count(&expected)
	if envelope.Data.Total != expected {
		t.Fatalf("total = %d, want %d", envelope.Data.Total, expected)
	}
	for _, entry := range append(envelope.Data.Recent, envelope.Data.MyRecent...) {
		if entry.SiteID != fixtures.Site.ID || entry.IsArchived {
			t.Fatal("dashboard scope leak")
		}
	}
	for _, entry := range envelope.Data.MyRecent {
		if entry.UpdatedBy == nil || *entry.UpdatedBy != fixtures.Author.ID {
			t.Fatal("wrong editor")
		}
	}
	response = env.Request(t, http.MethodGet, "/api/admin/site-1/content/article/"+fixtures.ArticleEntry.ID.String()+"/versions?limit=1", nil, &fixtures.Author)
	if response.Code != 200 {
		t.Fatalf("versions: %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), `"document"`) || strings.Contains(response.Body.String(), `"taxonomy_snapshot"`) {
		t.Fatal("history loads full documents")
	}
	var page struct {
		Data []services.ContentVersionSummary `json:"data"`
		Meta struct {
			Limit int
			Total int
		}
	}
	testsupport.DecodeJSON(t, response, &page)
	if len(page.Data) != 1 || page.Meta.Limit != 1 || page.Meta.Total < 1 {
		t.Fatalf("bad version page: %s", response.Body.String())
	}
	denied := env.Request(t, http.MethodGet, "/api/admin/site-2/dashboard", nil, &fixtures.ScopedEditor)
	if denied.Code != http.StatusForbidden {
		t.Fatalf("expected scoped dashboard forbidden, got %d", denied.Code)
	}
}

func TestPublicReferenceQueriesAreBatched(t *testing.T) {
	env, fixtures := setupSeed(t)
	schema, err := fixtures.ArticleType.DecodeSchema()
	if err != nil {
		t.Fatal(err)
	}
	schema.Fields = append(schema.Fields, models.ContentField{Key: "related", Type: "reference", Multiple: true})
	payload, _ := json.Marshal(schema)
	var schemaMap models.JSONMap
	if err := json.Unmarshal(payload, &schemaMap); err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Model(&fixtures.ArticleType).Update("schema", schemaMap).Error; err != nil {
		t.Fatal(err)
	}
	var version models.ContentVersion
	if err := env.DB.First(&version, "id = ?", fixtures.ArticleEntry.PublishedVersionID).Error; err != nil {
		t.Fatal(err)
	}
	repeated := make([]string, 100)
	for i := range repeated {
		repeated[i] = fixtures.ArticleEntry.ID.String()
	}
	version.Document["related"] = repeated
	if err := env.DB.Model(&version).Update("document", version.Document).Error; err != nil {
		t.Fatal(err)
	}
	queries := 0
	callback := "performance:query_count"
	if err := env.DB.Callback().Query().Before("gorm:query").Register(callback, func(*gorm.DB) { queries++ }); err != nil {
		t.Fatal(err)
	}
	defer env.DB.Callback().Query().Remove(callback)
	service := services.NewContentService(env.DB)
	if _, err := service.ListPublicContent(fixtures.Site.ID, "article", services.PublicContentFilters{Limit: 100}); err != nil {
		t.Fatal(err)
	}
	baseline := queries
	queries = 0
	page, err := service.ListPublicContent(fixtures.Site.ID, "article", services.PublicContentFilters{Limit: 100, Include: []string{"references"}})
	if err != nil {
		t.Fatal(err)
	}
	if queries > baseline+3 {
		t.Fatalf("reference expansion added %d queries for one unique reference", queries-baseline)
	}
	if len(page.Items) == 0 {
		t.Fatal("missing published content")
	}
	refs, ok := page.Items[0].Fields["related"].([]any)
	if !ok || len(refs) != 100 {
		t.Fatalf("invalid reference expansion: %#v", page.Items[0].Fields["related"])
	}
	t.Logf("100 repeated references add %d queries", queries-baseline)
}

func TestContentQueriesRespectCancellation(t *testing.T) {
	env, fixtures := setupSeed(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := services.NewContentService(env.DB).WithContext(ctx).ListPublicContent(fixtures.Site.ID, "article", services.PublicContentFilters{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}

// seedPerformanceEntries adds 20,000 articles, a second apart, to the
// disposable integration database. Each gets the translation group the content
// service would give it, so plans see a realistic one-group-per-entry table.
// They are live under publishedVersionID, or never published when it is nil.
func seedPerformanceEntries(tb testing.TB, env *testsupport.TestEnv, f testsupport.Fixtures, stage string, publishedVersionID *uuid.UUID) {
	tb.Helper()
	if err := env.DB.Exec(`WITH groups AS (
     INSERT INTO content_translation_groups (site_id,content_type_id,created_at)
     SELECT @site, @type, now() FROM generate_series(1,20000)
     RETURNING id
   ), numbered AS (SELECT id, row_number() OVER () AS n FROM groups)
   INSERT INTO content_entries (site_id,content_type_id,locale_code,translation_group_id,slug,display_title,current_stage_key,is_archived,published_version_id,published_at,updated_at,created_at)
   SELECT @site, @type, 'en', numbered.id, 'performance-' || n, 'Performance ' || n, @stage, FALSE, CAST(@version AS uuid),
     CASE WHEN CAST(@version AS uuid) IS NOT NULL THEN now()-n*interval '1 second' END, now()-n*interval '1 second', now() FROM numbered`,
		map[string]any{"site": f.Site.ID, "type": f.ArticleType.ID, "stage": stage, "version": publishedVersionID}).Error; err != nil {
		tb.Fatal(err)
	}
	if err := env.DB.Exec("ANALYZE content_entries").Error; err != nil {
		tb.Fatal(err)
	}
}

func BenchmarkContentListQueries(b *testing.B) {
	env := testsupport.Setup(b)
	env.Reset(b)
	fixtures := env.Seed(b)
	seedPerformanceEntries(b, env, fixtures, "draft", nil)
	var plan []string
	if err := env.DB.Raw(`EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) SELECT * FROM content_entries
 WHERE site_id = ? AND content_type_id = ? AND is_archived = FALSE ORDER BY updated_at DESC, id DESC LIMIT 20`, fixtures.Site.ID, fixtures.ArticleType.ID).Scan(&plan).Error; err != nil {
		b.Fatal(err)
	}
	b.Log(strings.Join(plan, "\n"))
	service := services.NewContentService(env.DB)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, _, err := service.ListContentEntries(fixtures.Site.ID, "article", services.ContentEntryListFilters{Limit: 20}); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
}

func TestConcurrentResponseCacheMissesShareFill(t *testing.T) {
	_, fixtures := setupSeed(t)
	cache := middleware.GetCache()
	if cache == nil {
		t.Fatal("test response cache is not initialized")
	}
	t.Cleanup(cache.Flush)
	mux := chi.NewRouter()
	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	mux.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(middleware.RequireActivePublicSiteWithCache(true))
		r.Use(cache.Handler)
		r.Get("/test", func(w http.ResponseWriter, r *http.Request) {
			if calls.Add(1) == 1 {
				close(started)
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":"shared"}`))
		})
	})
	const clients = 12
	responses := make([]*httptest.ResponseRecorder, clients)
	var group sync.WaitGroup
	for i := 0; i < clients; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			responses[i] = httptest.NewRecorder()
			mux.ServeHTTP(responses[i], httptest.NewRequest(http.MethodGet, "/api/v1/"+fixtures.Site.ID+"/test", nil))
		}(i)
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		group.Wait()
		t.Fatal("fill did not start")
	}
	close(release)
	group.Wait()
	if calls.Load() != 1 {
		t.Fatalf("cache fills = %d, want 1", calls.Load())
	}
	for _, response := range responses {
		if response.Code != 200 || response.Body.String() != `{"data":"shared"}` {
			t.Fatalf("bad cached response: %d %s", response.Code, response.Body.String())
		}
	}
}

// flightWaitContext reports each read of Done. The response cache reads it only
// when a request starts waiting on another request's flight.
type flightWaitContext struct {
	context.Context
	waiting chan<- struct{}
}

func (c flightWaitContext) Done() <-chan struct{} {
	c.waiting <- struct{}{}
	return c.Context.Done()
}

func TestConcurrentUncacheableResponseWaitersRunTogether(t *testing.T) {
	_, fixtures := setupSeed(t)
	cache := middleware.GetCache()
	if cache == nil {
		t.Fatal("test response cache is not initialized")
	}
	t.Cleanup(cache.Flush)

	const clients = 6
	waiting := make(chan struct{}, clients)
	firstStarted := make(chan struct{})
	followersStarted := make(chan struct{}, clients-1)
	releaseFirst := make(chan struct{})
	releaseFollowers := make(chan struct{})
	releaseFirstOnce := sync.OnceFunc(func() { close(releaseFirst) })
	releaseFollowersOnce := sync.OnceFunc(func() { close(releaseFollowers) })
	var calls atomic.Int32
	mux := chi.NewRouter()
	mux.Route("/api/v1/{site}", func(r chi.Router) {
		r.Use(middleware.RequireActivePublicSiteWithCache(true))
		r.Use(cache.Handler)
		r.Get("/warm", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		})
		r.Get("/uncacheable", func(w http.ResponseWriter, request *http.Request) {
			if calls.Add(1) == 1 {
				close(firstStarted)
				<-releaseFirst
			} else {
				followersStarted <- struct{}{}
				<-releaseFollowers
			}
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte("unavailable"))
		})
	})

	// Load the site and its cache policies first, so the concurrent requests
	// below do no database work before they reach the cache.
	mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/"+fixtures.Site.ID+"/warm", nil))

	responses := make([]*httptest.ResponseRecorder, clients)
	var group sync.WaitGroup
	defer func() {
		releaseFirstOnce()
		releaseFollowersOnce()
		group.Wait()
	}()
	for i := 0; i < clients; i++ {
		group.Add(1)
		go func(i int) {
			defer group.Done()
			responses[i] = httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/v1/"+fixtures.Site.ID+"/uncacheable", nil)
			mux.ServeHTTP(responses[i], request.WithContext(flightWaitContext{request.Context(), waiting}))
		}(i)
	}

	select {
	case <-firstStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("first origin request did not start")
	}
	for i := 1; i < clients; i++ {
		select {
		case <-waiting:
		case <-time.After(5 * time.Second):
			t.Fatal("request did not join the first flight")
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("origin calls before release = %d, want 1", got)
	}
	releaseFirstOnce()
	for i := 1; i < clients; i++ {
		select {
		case <-followersStarted:
		case <-time.After(5 * time.Second):
			t.Fatal("uncacheable waiters were serialized at the origin")
		}
	}
	releaseFollowersOnce()
	group.Wait()
	if got := calls.Load(); got != clients {
		t.Fatalf("origin calls = %d, want %d", got, clients)
	}
	for _, response := range responses {
		if response.Code != http.StatusServiceUnavailable || response.Body.String() != "unavailable" {
			t.Fatalf("bad uncacheable response: %d %s", response.Code, response.Body.String())
		}
	}
}

func TestScheduledPublishingDrainsMultipleBatches(t *testing.T) {
	env, fixtures := setupSeed(t)
	now := time.Now().Add(-time.Hour)
	entries := make([]models.ContentEntry, 105)
	versions := make([]models.ContentVersion, 105)
	for i := range entries {
		entries[i] = models.ContentEntry{ID: uuid.New(), SiteID: fixtures.Site.ID, ContentTypeID: fixtures.ArticleType.ID, Slug: fmt.Sprintf("scheduled-batch-%d", i), CurrentStageKey: "scheduled", ScheduledAt: &now}
		versions[i] = models.ContentVersion{ID: uuid.New(), SiteID: fixtures.Site.ID, ContentEntryID: entries[i].ID, VersionNumber: 1, StageKey: "scheduled", Document: models.JSONMap{"title": "Scheduled"}}
		testsupport.PrepareDirectEntries(t, env.DB, &entries[i])
	}
	if err := env.DB.Create(&entries).Error; err != nil {
		t.Fatal(err)
	}
	if err := env.DB.Create(&versions).Error; err != nil {
		t.Fatal(err)
	}
	for i := range entries {
		if err := env.DB.Model(&entries[i]).Update("scheduled_version_id", versions[i].ID).Error; err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := services.NewContentService(env.DB).WithContext(ctx).PublishScheduledEntries(); err != nil {
		t.Fatal(err)
	}
	var count int64
	if err := env.DB.Model(&models.ContentEntry{}).Where("site_id = ? AND slug LIKE ? AND current_stage_key = ?", fixtures.Site.ID, "scheduled-batch-%", "published").Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	if count != 105 {
		t.Fatalf("published %d entries, want 105", count)
	}
}

func TestContentStatsAndBatchedDetail(t *testing.T) {
	env, f := setupSeed(t)
	service := services.NewContentService(env.DB)
	stats, err := service.ContentStats(f.Site.ID, "article", "")
	if err != nil {
		t.Fatal(err)
	}
	initialArchived := stats.Archived
	var expected int64
	env.DB.Model(&models.ContentEntry{}).Where("site_id = ? AND content_type_id = ? AND is_archived = FALSE", f.Site.ID, f.ArticleType.ID).Count(&expected)
	if stats.All != expected {
		t.Fatalf("all=%d expected=%d", stats.All, expected)
	}
	response := env.Request(t, "GET", "/api/admin/site-1/content/article/stats", nil, &f.Author)
	if response.Code != 200 {
		t.Fatalf("stats: %s", response.Body.String())
	}
	denied := env.Request(t, "GET", "/api/admin/site-2/content/article/stats", nil, &f.ScopedEditor)
	if denied.Code != 403 {
		t.Fatalf("stats site scope: %d", denied.Code)
	}
	if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", f.ArticleEntry.ID).Update("current_stage_key", "custom_stage").Error; err != nil {
		t.Fatal(err)
	}
	stats, err = service.ContentStats(f.Site.ID, "article", "")
	if err != nil || stats.Stages["custom_stage"] != 1 {
		t.Fatalf("custom stage: %+v %v", stats, err)
	}
	if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", f.ArticleEntry.ID).Update("is_archived", true).Error; err != nil {
		t.Fatal(err)
	}
	stats, err = service.ContentStats(f.Site.ID, "article", "")
	if err != nil || stats.Archived != initialArchived+1 || stats.All != expected-1 || stats.Stages["custom_stage"] != 0 {
		t.Fatalf("archive counts: %+v %v", stats, err)
	}
	ids := make([]uuid.UUID, 3)
	for i := range ids {
		version := models.ContentVersion{ID: uuid.New(), SiteID: f.Site.ID, ContentEntryID: f.ArticleEntry.ID, VersionNumber: 100 + i, StageKey: "draft", CreatedBy: &f.Author.ID}
		if err := env.DB.Create(&version).Error; err != nil {
			t.Fatal(err)
		}
		ids[i] = version.ID
		link := models.ContentVersionTerm{ContentVersionID: version.ID, TaxonomyDefinitionID: f.CategoriesTax.ID, TaxonomyTermID: f.CategoryTerm.ID}
		if err := env.DB.Create(&link).Error; err != nil {
			t.Fatal(err)
		}
	}
	queries := 0
	callback := "audit:detail_queries"
	env.DB.Callback().Query().Before("gorm:query").Register(callback, func(*gorm.DB) { queries++ })
	defer env.DB.Callback().Query().Remove(callback)
	baseline := 0
	for n := 1; n <= 3; n++ {
		updates := map[string]any{"draft_version_id": ids[0], "published_version_id": nil, "scheduled_version_id": nil}
		if n >= 2 {
			updates["published_version_id"] = ids[1]
		}
		if n == 3 {
			updates["scheduled_version_id"] = ids[2]
		}
		if err := env.DB.Model(&models.ContentEntry{}).Where("id = ?", f.ArticleEntry.ID).Updates(updates).Error; err != nil {
			t.Fatal(err)
		}
		queries = 0
		detail, err := service.GetContentEntry(f.Site.ID, "article", f.ArticleEntry.ID.String())
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			baseline = queries
		}
		if queries != baseline {
			t.Fatalf("%d versions: %d queries versus %d", n, queries, baseline)
		}
		if detail.DraftVersion.ID != ids[0] || len(detail.DraftTaxonomies[f.CategoriesTax.Key]) != 1 {
			t.Fatal("incorrect detail")
		}
	}
	t.Logf("detail SQL queries for 1-3 distinct versions: %d", baseline)
	comparison, err := service.CompareVersions(f.Site.ID, "article", f.ArticleEntry.ID.String(), ids[0].String(), ids[2].String())
	if err != nil || comparison.BaseVersion.ID != ids[0] || comparison.TargetVersion.ID != ids[2] {
		t.Fatalf("comparison: %v", err)
	}
}

func TestReplayCleanupIsOffRequestPath(t *testing.T) {
	env, f := setupSeed(t)
	device := testsupport.NewTestDeviceKey(t)
	session, err := services.CreateUserSessionWithDB(env.DB, f.Admin.ID, string(device.PublicJWK), device.Thumbprint, "cleanup test", "192.0.2.1")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if ok, err := services.RecordDeviceProofWithDB(env.DB, session.ID, "expired", now.Add(-10*time.Minute)); err != nil || !ok {
		t.Fatal(err)
	}
	if ok, err := services.RecordDeviceProofWithDB(env.DB, session.ID, "active", now); err != nil || !ok {
		t.Fatal(err)
	}
	var count int64
	env.DB.Model(&models.DeviceProofReplay{}).Where("session_id = ?", session.ID).Count(&count)
	if count != 2 {
		t.Fatal("request unexpectedly cleaned replay records")
	}
	if err := services.CleanupExpiredDeviceProofs(context.Background(), env.DB, now); err != nil {
		t.Fatal(err)
	}
	env.DB.Model(&models.DeviceProofReplay{}).Where("session_id = ?", session.ID).Count(&count)
	if count != 1 {
		t.Fatalf("remaining=%d", count)
	}
	if ok, err := services.RecordDeviceProofWithDB(env.DB, session.ID, "active", now); err != nil || ok {
		t.Fatalf("replay accepted: %v", err)
	}
}

func BenchmarkPermissionRefresh(b *testing.B) {
	env := testsupport.Setup(b)
	env.Reset(b)
	env.Seed(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		middleware.InvalidatePermissionCache()
		if len(middleware.PermissionsForRole("editor")) == 0 {
			b.Fatal("permissions unavailable")
		}
	}
}
func BenchmarkAuditInsert(b *testing.B) {
	env := testsupport.Setup(b)
	env.Reset(b)
	f := env.Seed(b)
	pool, err := env.DB.DB()
	if err != nil {
		b.Fatal(err)
	}
	before := pool.Stats()
	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if err := services.NewAuditService().Log(f.Admin.ID, "update", "content", f.ArticleEntry.ID.String(), f.Site.ID, nil, map[string]any{"benchmark": true}, "192.0.2.1", "benchmark"); err != nil {
				b.Error(err)
			}
		}
	})
	b.StopTimer()
	after := pool.Stats()
	b.Logf("pool waits=%d wait_time=%s idle_closed=%d idle_timeout_closed=%d lifetime_closed=%d open=%d idle=%d", after.WaitCount-before.WaitCount, after.WaitDuration-before.WaitDuration, after.MaxIdleClosed-before.MaxIdleClosed, after.MaxIdleTimeClosed-before.MaxIdleTimeClosed, after.MaxLifetimeClosed-before.MaxLifetimeClosed, after.OpenConnections, after.Idle)
}

func TestSearchAndPublishedQueryPlans(t *testing.T) {
	env, f := setupSeed(t)
	// Representative volume belongs only to the disposable integration database.
	form := models.Form{SiteID: f.Site.ID, Name: "Performance", Slug: "performance"}
	if err := env.DB.Create(&form).Error; err != nil {
		t.Fatal(err)
	}
	seedPerformanceEntries(t, env, f, "published", f.ArticleEntry.PublishedVersionID)
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO assets (site_id,filename,storage_key,url,mime_type,size_bytes,created_at)
   SELECT ?, 'performance-' || n || '.png', 'test/' || n, 'https://example.invalid/' || n, 'image/png', 1024,now() FROM generate_series(1,20000) n`, []any{f.Site.ID}},
		{`INSERT INTO form_responses (site_id,form_id,payload,submitted_at)
   SELECT ?, ?, jsonb_build_object('message','Performance ' || n),now() FROM generate_series(1,20000) n`, []any{f.Site.ID, form.ID}},
	} {
		if err := env.DB.Exec(statement.sql, statement.args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, table := range []string{"assets", "form_responses"} {
		if err := env.DB.Exec("ANALYZE " + table).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, query := range []struct {
		name, sql string
		args      []any
	}{
		{"content search", `SELECT count(*) FROM content_entries WHERE site_id=? AND content_type_id=? AND is_archived=FALSE AND (display_title ILIKE '%999%' OR slug ILIKE '%999%')`, []any{f.Site.ID, f.ArticleType.ID}},
		{"asset search", `SELECT count(*) FROM assets WHERE site_id=? AND deletion_pending=FALSE AND (filename ILIKE '%999%' OR alt_text ILIKE '%999%')`, []any{f.Site.ID}},
		{"form search", `SELECT count(*) FROM form_responses WHERE site_id=? AND form_id=? AND payload::text ILIKE '%999%'`, []any{f.Site.ID, form.ID}},
		{"published listing", `SELECT * FROM content_entries WHERE site_id=? AND content_type_id=? AND locale_code='en' AND is_archived=FALSE AND published_version_id IS NOT NULL ORDER BY published_at DESC LIMIT 20`, []any{f.Site.ID, f.ArticleType.ID}},
	} {
		var plan []string
		if err := env.DB.Raw("EXPLAIN (ANALYZE, BUFFERS, FORMAT TEXT) "+query.sql, query.args...).Scan(&plan).Error; err != nil {
			t.Fatal(err)
		}
		t.Logf("%s:\n%s", query.name, strings.Join(plan, "\n"))
		if query.name == "published listing" && !strings.Contains(strings.Join(plan, " "), "idx_content_entries_published") {
			t.Fatal("published listing did not use composite index")
		}
	}
}
