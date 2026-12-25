// Package pipeline orchestrates a source-neutral migration run: terms first, then
// posts with their media, pushed in batches to the CMS plugin API. Progress
// is checkpointed in the local state store so runs are resumable.
package pipeline

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"sync"

	"github.com/walnut-cms/walnutcms/internal/htmltiptap"
	"github.com/walnut-cms/walnutcms/internal/netguard"
	"github.com/walnut-cms/walnutcms/sidecars/migration"
	"github.com/walnut-cms/walnutcms/sidecars/migration/cmsclient"
	"github.com/walnut-cms/walnutcms/sidecars/migration/state"
)

const (
	entryBatchSize       = 50
	defaultMediaMaxBytes = 512 << 20 // 512 MiB per asset
)

type Config struct {
	Source        migration.Source
	Client        *cmsclient.Client
	Store         *state.Store
	TypeKey       string
	MediaBaseURL  string            // overrides the host of media URLs (site moved)
	AuthorMap     map[string]string // wp login -> CMS user email
	DefaultAuthor string            // fallback email
	Concurrency   int               // parallel media downloads
	DryRun        bool
	// MediaLoader optionally resolves source media from a local export bundle.
	// Returning found=false falls back to the normal HTTP downloader.
	MediaLoader func(context.Context, string) (media *migration.MediaStream, found bool, err error)
	// MediaProxy, when set, sends media downloads through the plugin
	// runner's egress proxy, which enforces public destinations itself.
	MediaProxy *url.URL
	// MediaHTTP, when set, replaces the default netguard-hardened client and
	// skips static SSRF URL checks. Production must leave this nil.
	MediaHTTP *http.Client
}

// Progress is read by the heartbeat goroutine; all access goes through the
// mutex.
type Progress struct {
	mu          sync.Mutex
	Phase       string
	Done        int
	Total       int
	Failed      int
	Warned      int
	MediaDone   int
	MediaFailed int
	Message     string
}

func (p *Progress) set(fn func(*Progress)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fn(p)
}

// Totals returns the entry counters: done includes entries with warnings.
func (p *Progress) Totals() (done, warned, failed, mediaDone, mediaFailed int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Done, p.Warned, p.Failed, p.MediaDone, p.MediaFailed
}

func (p *Progress) Snapshot() map[string]interface{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return map[string]interface{}{
		"phase":        p.Phase,
		"done":         p.Done,
		"total":        p.Total,
		"failed":       p.Failed,
		"media_done":   p.MediaDone,
		"media_failed": p.MediaFailed,
		"message":      p.Message,
	}
}

type Runner struct {
	cfg      Config
	progress *Progress
	media    *mediaFetcher

	terms       map[string][]migration.Term // taxonomy -> terms (small, kept in memory)
	totalPosts  int
	pendingByID map[string]*pendingEntry
	batch       []cmsclient.EntryInput
	// report collects per-entry outcomes worth an admin's attention; it is
	// printed when the run ends so it lands in the run log tail.
	report []reportLine
}

type pendingEntry struct {
	title    string
	warnings []string
}

type reportLine struct {
	label    string
	failed   bool
	messages []string
}

const (
	maxReportEntries     = 200
	maxReportMessageRune = 300
)

func New(cfg Config, progress *Progress) *Runner {
	if cfg.TypeKey == "" {
		cfg.TypeKey = "article"
	}
	if cfg.Concurrency <= 0 {
		cfg.Concurrency = 2
	}
	if cfg.Concurrency > 4 {
		cfg.Concurrency = 4
	}
	guard := netguard.NewClient(netguard.DefaultImporterPolicy())
	if cfg.MediaProxy != nil {
		guard = netguard.NewProxiedClient(netguard.DefaultImporterPolicy(), cfg.MediaProxy)
	}
	httpClient := guard.HTTPClient()
	if cfg.MediaHTTP != nil {
		httpClient = cfg.MediaHTTP
	}
	return &Runner{
		cfg:      cfg,
		progress: progress,
		media: &mediaFetcher{
			cfg:       cfg,
			semaphore: make(chan struct{}, cfg.Concurrency),
			http:      httpClient,
			progress:  progress,
			maxBytes:  defaultMediaMaxBytes,
		},
		terms:       map[string][]migration.Term{},
		pendingByID: map[string]*pendingEntry{},
	}
}

// Run executes the migration. Pass 1 indexes terms and attachments (a post's
// featured image can reference an attachment that appears later in the file);
// pass 2 processes posts. Both passes stream with constant memory.
func (r *Runner) Run(ctx context.Context) error {
	if limit, err := r.cfg.Client.GetLimits(ctx); err == nil && limit > 0 {
		r.media.maxBytes = limit
	}

	r.progress.set(func(p *Progress) { p.Phase = "scan" })
	log.Printf("pass 1: indexing terms and attachments")

	if err := r.cfg.Source.Scan(ctx, &indexSink{runner: r}); err != nil {
		return fmt.Errorf("index pass: %w", err)
	}
	log.Printf("pass 1 done: %d categories, %d tags, %d posts to process",
		len(r.terms["categories"]), len(r.terms["tags"]), r.totalPosts)
	r.progress.set(func(p *Progress) { p.Total = r.totalPosts })

	if err := r.pushTerms(ctx); err != nil {
		return err
	}

	r.progress.set(func(p *Progress) { p.Phase = "posts" })
	log.Printf("pass 2: importing posts")
	if err := r.cfg.Source.Scan(ctx, &postSink{runner: r, ctx: ctx}); err != nil {
		return fmt.Errorf("post pass: %w", err)
	}
	if err := r.flushBatch(ctx); err != nil {
		return err
	}

	r.progress.set(func(p *Progress) { p.Phase = "done" })
	r.logReport()
	done, warned, failed, _, _ := r.progress.Totals()
	log.Printf("run complete: %d entries done (%d with warnings), %d failed; media %d uploaded, %d failed",
		done, warned, failed, r.media.okCount(), r.media.failCount())
	return nil
}

// recordOutcome remembers an entry's warnings or failure for the end-of-run
// report.
func (r *Runner) recordOutcome(label string, failed bool, messages []string) {
	if len(messages) == 0 {
		return
	}
	r.report = append(r.report, reportLine{label: label, failed: failed, messages: messages})
}

// logReport prints every entry that failed or carries warnings, then every
// media file that could not be imported. It runs last so the run log tail
// the admin sees keeps it even for long imports.
func (r *Runner) logReport() {
	if len(r.report) > 0 {
		log.Printf("entries needing review (%d):", len(r.report))
		for index, line := range r.report {
			if index == maxReportEntries {
				log.Printf("  ... and %d more", len(r.report)-index)
				break
			}
			kind := "warning"
			if line.failed {
				kind = "FAILED"
			}
			for _, message := range line.messages {
				log.Printf("  %s %s: %s", kind, line.label, truncateRunes(message, maxReportMessageRune))
			}
		}
	}
	failures := r.media.failures()
	if len(failures) > 0 {
		log.Printf("media not imported (%d):", len(failures))
		for index, failure := range failures {
			if index == maxReportEntries {
				log.Printf("  ... and %d more", len(failures)-index)
				break
			}
			log.Printf("  %s: %s", truncateRunes(failure.url, maxReportMessageRune), truncateRunes(failure.err, maxReportMessageRune))
		}
	}
}

func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "..."
}

func entryLabel(title, externalID string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return externalID
	}
	return fmt.Sprintf("%q (%s)", truncateRunes(title, 80), externalID)
}

type indexSink struct{ runner *Runner }

func (s *indexSink) OnTerm(term migration.Term) error {
	s.runner.terms[term.Taxonomy] = append(s.runner.terms[term.Taxonomy], term)
	return nil
}

func (s *indexSink) OnItem(item migration.Item) error {
	if item.Kind == "attachment" && item.AttachmentURL != "" {
		return s.runner.cfg.Store.SetAttachmentURL(item.ID, item.AttachmentURL)
	}
	if item.Status != "skip" {
		s.runner.totalPosts++
	}
	return nil
}

func (r *Runner) pushTerms(ctx context.Context) error {
	r.progress.set(func(p *Progress) { p.Phase = "terms" })

	for _, taxonomy := range []string{"categories", "tags"} {
		termByID := make(map[string]migration.Term)
		var batch []cmsclient.TermInput
		for _, term := range r.terms[taxonomy] {
			termByID[term.ExternalID] = term
			done, err := r.cfg.Store.TermDone(term.ExternalID)
			if err != nil {
				return err
			}
			if done {
				continue
			}
			batch = append(batch, toTermInput(term))
		}
		if len(batch) == 0 {
			continue
		}
		if r.cfg.DryRun {
			log.Printf("dry-run: would import %d %s", len(batch), taxonomy)
			continue
		}

		// A term whose parent lives in a not-yet-sent batch comes back with a
		// TermID and a "left unparented" warning. Defer those instead of
		// marking them done, then reconcile once every parent has a server-side
		// ref — otherwise large/unordered category trees stay unparented.
		var deferred []string
		for start := 0; start < len(batch); start += 500 {
			end := min(start+500, len(batch))
			results, err := r.cfg.Client.ImportTerms(ctx, r.cfg.Source.Name(), taxonomy, batch[start:end])
			if err != nil {
				return fmt.Errorf("import %s: %w", taxonomy, err)
			}
			for _, result := range results {
				if result.TermID == "" {
					log.Printf("term %s failed: %s", result.ExternalID, result.Error)
					continue
				}
				if result.Error != "" {
					deferred = append(deferred, result.ExternalID)
					continue
				}
				if err := r.cfg.Store.SetTermDone(result.ExternalID, result.TermID); err != nil {
					return err
				}
			}
		}

		if len(deferred) > 0 {
			if err := r.reconcileTermParents(ctx, taxonomy, deferred, termByID); err != nil {
				return err
			}
		}
		log.Printf("imported %d %s", len(batch), taxonomy)
	}
	return nil
}

func toTermInput(term migration.Term) cmsclient.TermInput {
	return cmsclient.TermInput{
		ExternalID:       term.ExternalID,
		Name:             term.Name,
		Slug:             term.Slug,
		Description:      term.Description,
		ParentExternalID: term.ParentExternalID,
	}
}

// reconcileTermParents re-sends terms that were left unparented on the first
// pass. By now every term has a server-side ref, so the import wires the parent
// links. A term still flagged afterward has a genuinely missing parent (or a
// cycle); it is marked done anyway since further retries cannot help.
func (r *Runner) reconcileTermParents(ctx context.Context, taxonomy string, deferred []string, termByID map[string]migration.Term) error {
	reconcile := make([]cmsclient.TermInput, 0, len(deferred))
	for _, externalID := range deferred {
		reconcile = append(reconcile, toTermInput(termByID[externalID]))
	}

	for start := 0; start < len(reconcile); start += 500 {
		end := min(start+500, len(reconcile))
		results, err := r.cfg.Client.ImportTerms(ctx, r.cfg.Source.Name(), taxonomy, reconcile[start:end])
		if err != nil {
			return fmt.Errorf("reconcile %s parents: %w", taxonomy, err)
		}
		for _, result := range results {
			if result.TermID == "" {
				log.Printf("term %s failed on reconcile: %s", result.ExternalID, result.Error)
				continue
			}
			if result.Error != "" {
				log.Printf("term %s still unparented after reconcile: %s", result.ExternalID, result.Error)
			}
			if err := r.cfg.Store.SetTermDone(result.ExternalID, result.TermID); err != nil {
				return err
			}
		}
	}
	return nil
}

type postSink struct {
	runner *Runner
	ctx    context.Context
}

func (s *postSink) OnTerm(migration.Term) error { return nil }

func (s *postSink) OnItem(item migration.Item) error {
	if item.Kind == "attachment" || item.Status == "skip" {
		return nil
	}
	return s.runner.processPost(s.ctx, item)
}

func (r *Runner) processPost(ctx context.Context, item migration.Item) error {
	externalID := "post:" + item.ID

	existing, err := r.cfg.Store.GetItem(externalID)
	if err != nil {
		return err
	}
	if existing != nil && (existing.Status == state.StatusDone || existing.Status == state.StatusWarn) {
		r.progress.set(func(p *Progress) { p.Done++ })
		return nil
	}

	var warnings []string

	// Resolve media: featured image + inline images, downloaded in parallel.
	inlineURLs := extractImageURLs(item.ContentHTML)
	featuredURL := ""
	if item.FeaturedImageURL != "" {
		featuredURL = item.FeaturedImageURL
	} else if item.FeaturedMediaRef != "" {
		featuredURL, _ = r.cfg.Store.GetAttachmentURL(item.FeaturedMediaRef)
		if featuredURL == "" {
			warnings = append(warnings, fmt.Sprintf("featured attachment %s not found in export", item.FeaturedMediaRef))
		}
	}
	warnings = append(warnings, item.Warnings...)

	allURLs := inlineURLs
	if featuredURL != "" {
		allURLs = append(allURLs, featuredURL)
	}
	resolved := r.media.fetchAll(ctx, allURLs)

	document := map[string]interface{}{
		"title": item.Title,
	}

	doc, unresolved := htmltiptap.ConvertWithImages(item.ContentHTML, func(src string) (string, bool) {
		if media, ok := resolved[src]; ok && media.URL != "" {
			return media.URL, true
		}
		return "", false
	})
	document["content"] = doc
	for _, src := range unresolved {
		warnings = append(warnings, "inline image kept at original URL: "+src)
	}

	if excerpt := htmltiptap.StripHTML(item.ExcerptHTML); excerpt != "" {
		document["excerpt"] = excerpt
	}
	if item.SEODesc != "" {
		document["meta_description"] = item.SEODesc
	}
	if featuredURL != "" {
		if media, ok := resolved[featuredURL]; ok && media.AssetID != "" {
			document["featured_image"] = media.AssetID
		} else {
			warnings = append(warnings, "featured image upload failed: "+featuredURL)
		}
	}

	entry := cmsclient.EntryInput{
		ExternalID:              externalID,
		Slug:                    item.Slug,
		Title:                   item.Title,
		Document:                document,
		TaxonomyTermExternalIDs: item.TermRefs,
		Status:                  item.Status,
	}
	entry.AuthorEmail, entry.FallbackAuthorEmail = r.resolveAuthor(item.AuthorKey)
	if !item.Date.IsZero() {
		date := item.Date
		switch item.Status {
		case "published":
			entry.PublishedAt = &date
		case "scheduled":
			entry.ScheduledAt = &date
		}
	} else if item.Status == "scheduled" {
		// Scheduled requires a date; fall back to draft rather than failing.
		entry.Status = "draft"
		warnings = append(warnings, "scheduled post had no date; imported as draft")
	}

	if r.cfg.DryRun {
		r.recordOutcome(entryLabel(item.Title, externalID), false, warnings)
		r.progress.set(func(p *Progress) {
			p.Done++
			if len(warnings) > 0 {
				p.Warned++
			}
		})
		return nil
	}

	r.pendingByID[externalID] = &pendingEntry{title: item.Title, warnings: warnings}
	r.batch = append(r.batch, entry)
	if len(r.batch) >= entryBatchSize {
		return r.flushBatch(ctx)
	}
	return nil
}

func (r *Runner) flushBatch(ctx context.Context) error {
	if len(r.batch) == 0 {
		return nil
	}

	results, err := r.cfg.Client.ImportEntries(ctx, r.cfg.Source.Name(), r.cfg.TypeKey, r.batch)
	if err != nil {
		// Mark the whole batch failed locally; a re-run retries it and the
		// server-side ledger keeps retries idempotent.
		for _, entry := range r.batch {
			_ = r.cfg.Store.SetItem(entry.ExternalID, state.ItemState{
				Status: state.StatusFailed,
				Error:  err.Error(),
			})
		}
		r.progress.set(func(p *Progress) { p.Failed += len(r.batch) })
		r.batch = r.batch[:0]
		return fmt.Errorf("import entries: %w", err)
	}

	for _, result := range results {
		pending := r.pendingByID[result.ExternalID]
		warnings := result.Warnings
		title := ""
		if pending != nil {
			warnings = append(pending.warnings, warnings...)
			title = pending.title
		}
		delete(r.pendingByID, result.ExternalID)
		label := entryLabel(title, result.ExternalID)

		itemState := state.ItemState{EntryID: result.EntryID, Warnings: warnings}
		switch {
		case result.Action == "failed":
			itemState.Status = state.StatusFailed
			itemState.Error = result.Error
			log.Printf("post %s failed: %s", result.ExternalID, result.Error)
			r.recordOutcome(label, true, append([]string{result.Error}, warnings...))
			r.progress.set(func(p *Progress) { p.Failed++ })
		case len(warnings) > 0:
			itemState.Status = state.StatusWarn
			r.recordOutcome(label, false, warnings)
			r.progress.set(func(p *Progress) { p.Done++; p.Warned++ })
		default:
			itemState.Status = state.StatusDone
			r.progress.set(func(p *Progress) { p.Done++ })
		}
		if err := r.cfg.Store.SetItem(result.ExternalID, itemState); err != nil {
			return err
		}
	}

	r.batch = r.batch[:0]
	return nil
}

// resolveAuthor returns the author email for a source author and the email
// the CMS falls back to when that one has no matching user. A mapped author
// falls back to the default author; an unmapped one is the default author.
func (r *Runner) resolveAuthor(login string) (author, fallback string) {
	if email, ok := r.cfg.AuthorMap[login]; ok && strings.TrimSpace(email) != "" {
		return email, r.cfg.DefaultAuthor
	}
	return r.cfg.DefaultAuthor, ""
}

type mediaFetcher struct {
	cfg       Config
	semaphore chan struct{}
	http      *http.Client
	progress  *Progress
	maxBytes  int64

	mu       sync.Mutex
	ok       int
	failed   int
	failList []mediaFailure
}

type mediaFailure struct {
	url string
	err string
}

func (m *mediaFetcher) okCount() int   { m.mu.Lock(); defer m.mu.Unlock(); return m.ok }
func (m *mediaFetcher) failCount() int { m.mu.Lock(); defer m.mu.Unlock(); return m.failed }

func (m *mediaFetcher) failures() []mediaFailure {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]mediaFailure(nil), m.failList...)
}

// fetchAll ensures every URL is uploaded (or known-failed), in parallel, and
// returns the resolution map. Results are checkpointed in the state store so
// media never downloads twice across posts or runs.
func (m *mediaFetcher) fetchAll(ctx context.Context, urls []string) map[string]state.MediaState {
	results := make(map[string]state.MediaState, len(urls))
	var mu sync.Mutex
	var wg sync.WaitGroup

	seen := map[string]bool{}
	for _, sourceURL := range urls {
		if sourceURL == "" || seen[sourceURL] {
			continue
		}
		seen[sourceURL] = true

		wg.Add(1)
		go func(sourceURL string) {
			defer wg.Done()
			m.semaphore <- struct{}{}
			defer func() { <-m.semaphore }()

			media := m.ensure(ctx, sourceURL)
			mu.Lock()
			results[sourceURL] = media
			mu.Unlock()
		}(sourceURL)
	}
	wg.Wait()
	return results
}

func (m *mediaFetcher) ensure(ctx context.Context, sourceURL string) state.MediaState {
	if cached, err := m.cfg.Store.GetMedia(sourceURL); err == nil && cached != nil && cached.Status == state.StatusDone {
		return *cached
	}

	if m.cfg.DryRun {
		return state.MediaState{Status: state.StatusDone, URL: sourceURL}
	}

	media := m.fetch(ctx, sourceURL)
	_ = m.cfg.Store.SetMedia(sourceURL, media)

	m.mu.Lock()
	if media.Status == state.StatusDone {
		m.ok++
	} else {
		m.failed++
		m.failList = append(m.failList, mediaFailure{url: sourceURL, err: media.Error})
	}
	m.mu.Unlock()
	m.progress.set(func(p *Progress) {
		if media.Status == state.StatusDone {
			p.MediaDone++
		} else {
			p.MediaFailed++
		}
	})
	return media
}

func (m *mediaFetcher) fetch(ctx context.Context, sourceURL string) state.MediaState {
	if m.cfg.MediaLoader != nil {
		media, found, err := m.cfg.MediaLoader(ctx, sourceURL)
		if err != nil {
			return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
		}
		if found {
			if media == nil || media.Content == nil {
				return state.MediaState{Status: state.StatusFailed, Error: "bundled media stream is unavailable"}
			}
			defer media.Content.Close()
			return m.stageAndUpload(ctx, sourceURL, media.Filename, media.ContentType, media.Size, media.Content)
		}
	}
	downloadURL := m.rewriteMediaURL(sourceURL)
	if m.cfg.MediaHTTP == nil {
		if err := netguard.ValidateURL(downloadURL, netguard.DefaultImporterPolicy()); err != nil {
			return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, nil)
	if err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}

	resp, err := m.http.Do(req)
	if err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return state.MediaState{Status: state.StatusFailed, Error: fmt.Sprintf("HTTP %d from %s", resp.StatusCode, downloadURL)}
	}

	filename := path.Base(strings.SplitN(sourceURL, "?", 2)[0])
	if filename == "" || filename == "." || filename == "/" {
		filename = "media.bin"
	}
	return m.stageAndUpload(ctx, sourceURL, filename, strings.TrimSpace(resp.Header.Get("Content-Type")), resp.ContentLength, resp.Body)
}

type contextReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	select {
	case <-r.ctx.Done():
		return 0, r.ctx.Err()
	default:
		return r.reader.Read(p)
	}
}

func (m *mediaFetcher) stageAndUpload(ctx context.Context, sourceURL, filename, contentType string, declaredSize int64, content io.Reader) state.MediaState {
	if declaredSize > m.maxBytes {
		return state.MediaState{Status: state.StatusFailed, Error: fmt.Sprintf("media exceeds %d byte limit", m.maxBytes)}
	}
	tempFile, err := os.CreateTemp("", "walnut-import-media-*")
	if err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()
	if err := os.Chmod(tempPath, 0o600); err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}

	hash := sha256.New()
	writer := io.MultiWriter(tempFile, hash)
	copied, err := io.CopyN(writer, contextReader{ctx: ctx, reader: content}, m.maxBytes+1)
	if err != nil && err != io.EOF {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}
	if copied > m.maxBytes {
		return state.MediaState{Status: state.StatusFailed, Error: fmt.Sprintf("media exceeds %d byte limit", m.maxBytes)}
	}
	if err := tempFile.Close(); err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}

	if filename == "" || filename == "." || filename == "/" {
		filename = "media.bin"
	}
	checksumHex := hex.EncodeToString(hash.Sum(nil))
	return m.uploadFile(ctx, sourceURL, filename, contentType, tempPath, copied, checksumHex)
}

func (m *mediaFetcher) uploadFile(ctx context.Context, sourceURL, filename, contentType, path string, size int64, checksumHex string) state.MediaState {
	file, err := os.Open(path)
	if err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}
	defer file.Close()

	externalID := "media:" + hashString(sourceURL)
	result, err := m.cfg.Client.UploadAsset(ctx, m.cfg.Source.Name(), externalID, checksumHex, "", filename, contentType, size, file)
	if err != nil {
		return state.MediaState{Status: state.StatusFailed, Error: err.Error()}
	}
	return state.MediaState{Status: state.StatusDone, AssetID: result.AssetID, URL: result.URL}
}

// rewriteMediaURL swaps the scheme+host when --media-base-url is set (the
// original site moved or sits behind a different hostname now). Only URLs of
// the exported site change: relative ones, Ghost's __GHOST_URL__ ones, and
// absolute ones on a host the source reports as its own. Media hosted
// elsewhere keeps its URL.
func (m *mediaFetcher) rewriteMediaURL(sourceURL string) string {
	if m.cfg.MediaBaseURL == "" {
		return sourceURL
	}
	trimmed := strings.TrimPrefix(sourceURL, "__GHOST_URL__")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return sourceURL
	}
	base, err := url.Parse(m.cfg.MediaBaseURL)
	if err != nil {
		return sourceURL
	}
	if !parsed.IsAbs() {
		return base.ResolveReference(parsed).String()
	}
	if !m.isSiteHost(parsed.Host) {
		return sourceURL
	}
	parsed.Scheme = base.Scheme
	parsed.Host = base.Host
	return parsed.String()
}

// isSiteHost reports whether host served the exported site. A source that
// cannot say treats every host as its own.
func (m *mediaFetcher) isSiteHost(host string) bool {
	origin, ok := m.cfg.Source.(migration.SiteOriginSource)
	if !ok {
		return true
	}
	host = strings.ToLower(host)
	for _, known := range origin.SiteHosts() {
		if host == known || strings.TrimPrefix(host, "www.") == strings.TrimPrefix(known, "www.") {
			return true
		}
	}
	return false
}

var imgSrcPattern = regexp.MustCompile(`<img[^>]+src=["']([^"']+)["']`)

func extractImageURLs(content string) []string {
	matches := imgSrcPattern.FindAllStringSubmatch(content, -1)
	urls := make([]string, 0, len(matches))
	for _, match := range matches {
		// The converter sees decoded attribute values; match them so a
		// URL with "&amp;" in its query resolves to the uploaded asset.
		urls = append(urls, html.UnescapeString(match[1]))
	}
	return urls
}

func hashString(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:16])
}
