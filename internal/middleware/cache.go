package middleware

import (
	"bytes"
	"compress/gzip"
	"container/list"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/99designs/gqlgen/graphql/handler/lru"
	"github.com/go-chi/chi/v5"
	"github.com/vektah/gqlparser/v2/ast"
	"github.com/vektah/gqlparser/v2/parser"

	"github.com/walnut-cms/walnutcms/internal/httpencoding"
	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

const (
	maxResponseCacheBytes   = 64 << 20
	maxResponseEntryBytes   = 1 << 20
	maxResponseCacheEntries = 4096
	maxResponseFlights      = 256
)

type responseCacheItem struct {
	key, siteID string
	entry       *CacheEntry
	expires     time.Time
	size        int
}
type responseFlightKey struct {
	key        string
	generation uint64
}
type CacheMiddleware struct {
	localCacheEnabled bool
	mu                sync.Mutex
	entries           map[string]*list.Element
	sites             map[string]map[string]struct{}
	lru               *list.List
	bytes             int
	generation        uint64
	flights           map[responseFlightKey]chan struct{}
	policies          *services.CachePolicyResolver
}

var globalCache *CacheMiddleware

func GetCache() *CacheMiddleware {
	return globalCache
}

// InvalidateSiteResponseCache evicts a site's responses in every API process.
// This process keeps the site's metadata: call InvalidatePublicSiteCache
// first when that changes.
func InvalidateSiteResponseCache(siteID string) {
	services.InvalidatePublicResponses(siteID)
}

func NewCacheMiddleware() *CacheMiddleware {
	return NewCacheMiddlewareWithLocalCache(true)
}

func NewCacheMiddlewareWithLocalCache(enabled bool) *CacheMiddleware {
	cm := &CacheMiddleware{
		entries:           make(map[string]*list.Element),
		sites:             make(map[string]map[string]struct{}),
		lru:               list.New(),
		flights:           make(map[responseFlightKey]chan struct{}),
		policies:          services.NewCachePolicyResolver(enabled),
		localCacheEnabled: enabled,
	}
	globalCache = cm
	services.RegisterPublicCache(cm)
	// Site locales are read on every public request and are evicted together
	// with the responses.
	services.SetSiteLocaleCacheEnabled(enabled)
	return cm
}

// LocalCacheEnabled reports whether this process caches public responses and
// site metadata. Changes made elsewhere evict them through a notification, so
// a response can be outdated for the moment that takes to arrive.
func (cm *CacheMiddleware) LocalCacheEnabled() bool {
	return cm != nil && cm.localCacheEnabled
}

// CacheEntry is one stored response. Compressible bodies are kept only in
// Gzip, so the cache holds many more of them and hits skip compression; Body
// holds the identity bytes of the rest.
type CacheEntry struct {
	Body        []byte
	Gzip        []byte
	ContentType string
	ETag        string
	StatusCode  int
}

// newCacheEntry copies a response body for storage, gzip-encoding it when the
// content type is compressible and encoding makes it smaller.
func newCacheEntry(body []byte, contentType, etag string, statusCode int) *CacheEntry {
	entry := &CacheEntry{ContentType: contentType, ETag: etag, StatusCode: statusCode}
	if compressibleContentType(contentType) {
		if encoded, err := gzipBytes(body); err == nil && len(encoded) < len(body) {
			entry.Gzip = encoded
			return entry
		}
	}
	entry.Body = bytes.Clone(body)
	return entry
}

// write sends the entry, using the stored gzip bytes directly when the client
// accepts them. Setting Content-Encoding first makes the outer compression
// middleware pass the bytes through.
func (entry *CacheEntry) write(w http.ResponseWriter, r *http.Request) {
	if entry.Gzip == nil {
		w.WriteHeader(entry.StatusCode)
		_, _ = w.Write(entry.Body)
		return
	}
	if httpencoding.Accepts(r, "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Del("Content-Length")
		w.WriteHeader(entry.StatusCode)
		_, _ = w.Write(entry.Gzip)
		return
	}
	reader, err := gzip.NewReader(bytes.NewReader(entry.Gzip))
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	defer reader.Close()
	w.WriteHeader(entry.StatusCode)
	_, _ = io.Copy(w, reader)
}

// size estimates the memory an entry retains. It counts slice capacity, which
// the allocator rounds up, and a fixed allowance for list, map, and struct
// overhead, so the cache stays within its byte budget.
func (entry *CacheEntry) size(key, siteID string) int {
	return 2*len(key) + len(siteID) + cap(entry.Body) + cap(entry.Gzip) +
		len(entry.ContentType) + len(entry.ETag) + 512
}

type cachedResponseWriter struct {
	http.ResponseWriter
	body        bytes.Buffer
	statusCode  int
	streamed    bool
	wroteHeader bool
}

func (w *cachedResponseWriter) Write(b []byte) (int, error) {
	w.wroteHeader = true
	if w.streamed {
		return w.ResponseWriter.Write(b)
	}
	if w.body.Len()+len(b) > maxResponseEntryBytes {
		w.streamed = true
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Cache", "BYPASS")
		w.ResponseWriter.WriteHeader(w.statusCode)
		if _, err := w.ResponseWriter.Write(w.body.Bytes()); err != nil {
			return 0, err
		}
		w.body.Reset()
		return w.ResponseWriter.Write(b)
	}
	return w.body.Write(b)
}

func (w *cachedResponseWriter) WriteHeader(code int) {
	if w.wroteHeader || w.streamed {
		return
	}
	w.wroteHeader = true
	w.statusCode = code
}

type graphQLCacheInfo struct {
	OperationName string
	Query         string
	VariablesHash string
	IsMutation    bool
	SubmitForms   int
}

func (cm *CacheMiddleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, cacheable := inspectCacheableRequest(r)
		if !cacheable {
			if takeTurn(w, r) {
				next.ServeHTTP(w, r)
			}
			return
		}

		siteID := chi.URLParam(r, "site")
		protected := false
		if site := GetPublicSite(r.Context()); site != nil {
			protected = services.SiteRequiresAPIKeyFromSite(site)
			siteID = site.ID
		} else {
			requiresKey, err := services.SiteRequiresAPIKey(siteID)
			if err != nil {
				w.Header().Set("Cache-Control", "no-store")
				next.ServeHTTP(w, r)
				return
			}
			protected = requiresKey
		}
		for {
			if r.Context().Err() != nil {
				return
			}
			generation := cm.currentGeneration()
			if !cm.policies.Cached(siteID) && !takeTurn(w, r) {
				return
			}
			policy, err := cm.policies.Resolve(r.Context(), services.CachePolicyLookup{
				SiteID:               siteID,
				Method:               r.Method,
				Path:                 r.URL.Path,
				GraphQLOperationName: info.OperationName,
			})
			if err != nil {
				policy = services.DefaultCachePolicy()
			}

			if !policy.CacheEnabled {
				if !takeTurn(w, r) {
					return
				}
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Set("X-Cache", "BYPASS")
				next.ServeHTTP(w, r)
				return
			}

			key := cacheKey(r, siteID, info)
			entry, found := cm.get(key)
			if found {
				writeCacheHeaders(w, policy, entry.ETag, "HIT", protected)
				if entry.ContentType != "" {
					w.Header().Set("Content-Type", entry.ContentType)
				}
				if matchesETag(r, entry.ETag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				entry.write(w, r)
				return
			}

			if cm.localCacheEnabled && policy.ServerTTLSeconds > 0 {
				done, leader, retry := cm.beginFlight(key, generation)
				if retry {
					continue
				}
				if !leader && done != nil {
					yieldTurn(r)
					select {
					case <-r.Context().Done():
						return
					case <-done:
						// A flight may finish without storing a response. Let its
						// waiters run the origin concurrently in that case.
						if cm.currentGeneration() != generation {
							continue
						}
						if _, found := cm.get(key); found {
							continue
						}
					}
				}
				if leader {
					defer cm.endFlight(key, generation)
				}
			}
			if !takeTurn(w, r) {
				return
			}
			crw := &cachedResponseWriter{
				ResponseWriter: w,
				statusCode:     http.StatusOK,
			}
			next.ServeHTTP(crw, r)
			if crw.streamed {
				return
			}

			body := crw.body.Bytes()
			if crw.statusCode == http.StatusOK && len(body) > 0 {
				hash := md5.Sum(body)
				etag := `W/"` + hex.EncodeToString(hash[:]) + `"`
				cacheStatus := "BYPASS"
				if cm.localCacheEnabled {
					cacheStatus = "MISS"
				}
				writeCacheHeaders(w, policy, etag, cacheStatus, protected)

				var entry *CacheEntry
				if cm.localCacheEnabled && policy.ServerTTLSeconds > 0 && r.Context().Err() == nil {
					entry = newCacheEntry(body, w.Header().Get("Content-Type"), etag, crw.statusCode)
					cm.setIfCurrent(key, siteID, entry, time.Duration(policy.ServerTTLSeconds)*time.Second, generation)
				}
				// Revalidation must work without a local cache too: every reuse
				// of a public response asks the origin again.
				if matchesETag(r, etag) {
					w.WriteHeader(http.StatusNotModified)
					return
				}
				if entry != nil {
					// Serve the stored encoding so a miss compresses only once.
					entry.write(w, r)
					return
				}
			}

			w.WriteHeader(crw.statusCode)
			_, _ = w.Write(body)
			return
		}
	})
}

// matchesETag reports whether If-None-Match lists etag. Validators compare
// weakly, so a proxy that strengthened or weakened the tag still matches.
func matchesETag(r *http.Request, etag string) bool {
	for _, header := range r.Header.Values("If-None-Match") {
		for _, candidate := range strings.Split(header, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == strings.TrimPrefix(etag, "W/") {
				return true
			}
		}
	}
	return false
}

func (cm *CacheMiddleware) currentGeneration() uint64 {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.generation
}
func (cm *CacheMiddleware) get(key string) (*CacheEntry, bool) {
	if !cm.localCacheEnabled {
		return nil, false
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	node, ok := cm.entries[key]
	if !ok {
		return nil, false
	}
	item := node.Value.(*responseCacheItem)
	if !time.Now().Before(item.expires) {
		cm.remove(node)
		return nil, false
	}
	cm.lru.MoveToFront(node)
	return item.entry, true
}
func (cm *CacheMiddleware) remove(node *list.Element) {
	item := node.Value.(*responseCacheItem)
	delete(cm.entries, item.key)
	delete(cm.sites[item.siteID], item.key)
	if len(cm.sites[item.siteID]) == 0 {
		delete(cm.sites, item.siteID)
	}
	cm.bytes -= item.size
	cm.lru.Remove(node)
}
func (cm *CacheMiddleware) setIfCurrent(key, siteID string, entry *CacheEntry, ttl time.Duration, generation uint64) {
	if !cm.localCacheEnabled || ttl <= 0 || len(entry.Body) > maxResponseEntryBytes || len(entry.Gzip) > maxResponseEntryBytes {
		return
	}
	size := entry.size(key, siteID)
	if size > maxResponseCacheBytes {
		return
	}
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if generation != cm.generation {
		return
	}
	if node, ok := cm.entries[key]; ok {
		cm.remove(node)
	}
	for cm.bytes+size > maxResponseCacheBytes || cm.lru.Len() >= maxResponseCacheEntries {
		cm.remove(cm.lru.Back())
	}
	node := cm.lru.PushFront(&responseCacheItem{key: key, siteID: siteID, entry: entry, expires: time.Now().Add(ttl), size: size})
	cm.entries[key] = node
	if cm.sites[siteID] == nil {
		cm.sites[siteID] = make(map[string]struct{})
	}
	cm.sites[siteID][key] = struct{}{}
	cm.bytes += size
}
func (cm *CacheMiddleware) beginFlight(key string, generation uint64) (chan struct{}, bool, bool) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if generation != cm.generation {
		return nil, false, true
	}
	// Recheck after the cache miss: another leader may have just stored its result.
	if node := cm.entries[key]; node != nil && time.Now().Before(node.Value.(*responseCacheItem).expires) {
		return nil, false, true
	}
	flight := responseFlightKey{key, generation}
	if done, ok := cm.flights[flight]; ok {
		return done, false, false
	}
	if len(cm.flights) >= maxResponseFlights {
		return nil, false, false
	}
	done := make(chan struct{})
	cm.flights[flight] = done
	return done, true, false
}
func (cm *CacheMiddleware) endFlight(key string, generation uint64) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	flight := responseFlightKey{key, generation}
	if done, ok := cm.flights[flight]; ok {
		delete(cm.flights, flight)
		close(done)
	}
}

func inspectCacheableRequest(r *http.Request) (graphQLCacheInfo, bool) {
	// Preview reads return drafts for one holder; they are never stored or
	// served from the shared cache, whether or not the token is valid.
	if r.Header.Get(PreviewTokenHeader) != "" {
		return graphQLCacheInfo{}, false
	}
	if strings.HasSuffix(r.URL.Path, "/graphql") {
		info := inspectGraphQLRequest(r)
		return info, !info.IsMutation && strings.TrimSpace(info.Query) != ""
	}
	return graphQLCacheInfo{}, r.Method == http.MethodGet
}

type graphQLInspectionKey struct{}

// InspectGraphQL shares classification without bypassing gqlgen validation.
func InspectGraphQL(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info := inspectGraphQLRequest(r)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), graphQLInspectionKey{}, info)))
	})
}

func inspectGraphQLRequest(r *http.Request) (info graphQLCacheInfo) {
	if cached, ok := r.Context().Value(graphQLInspectionKey{}).(graphQLCacheInfo); ok {
		return cached
	}
	defer func() {
		info.IsMutation, info.SubmitForms = classifyGraphQLOperation(info.Query, info.OperationName)
	}()
	if r.Method == http.MethodGet {
		info.Query = r.URL.Query().Get("query")
		info.OperationName = r.URL.Query().Get("operationName")
		info.VariablesHash = hashString(r.URL.Query().Get("variables"))
		return info
	}
	if r.Method != http.MethodPost || r.Body == nil {
		info.IsMutation = true
		return info
	}

	yieldTurn(r)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		info.IsMutation = true
		return info
	}
	r.Body = io.NopCloser(bytes.NewReader(body))

	var payload struct {
		Query         string          `json:"query"`
		OperationName string          `json:"operationName"`
		Variables     json.RawMessage `json:"variables"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		info.IsMutation = true
		return info
	}

	info.Query = payload.Query
	info.OperationName = payload.OperationName
	info.VariablesHash = hashString(string(payload.Variables))
	return info
}

type graphQLClassification struct {
	isMutation  bool
	submitForms int
}

// graphQLClassifications remembers recent documents. Sites send the same few
// queries, and parsing is the expensive part of classifying one.
var graphQLClassifications = lru.New[graphQLClassification](512)

func classifyGraphQLOperation(query, operationName string) (isMutation bool, submitForms int) {
	key := hashString(query) + hashString(operationName)
	if known, ok := graphQLClassifications.Get(context.Background(), key); ok {
		return known.isMutation, known.submitForms
	}
	isMutation, submitForms = parseGraphQLOperation(query, operationName)
	graphQLClassifications.Add(context.Background(), key, graphQLClassification{isMutation, submitForms})
	return isMutation, submitForms
}

// parseGraphQLOperation parses the complete document and inspects the
// selected operation. Invalid or ambiguous documents are treated as
// non-cacheable mutations that do not submit a form.
func parseGraphQLOperation(query, operationName string) (isMutation bool, submitForms int) {
	document, err := parser.ParseQuery(&ast.Source{Input: query})
	if err != nil {
		return true, 0
	}
	operation := document.Operations.ForName(operationName)
	if operation == nil {
		return true, 0
	}
	return operation.Operation != ast.Query, countSubmitForms(document, operation)
}

// countSubmitForms returns how many submitForm executions the operation
// requests. GraphQL merges fields that share a response key, so each distinct
// alias is one execution; aliases are how a single request asks for several.
func countSubmitForms(document *ast.QueryDocument, operation *ast.OperationDefinition) int {
	if operation == nil || operation.Operation != ast.Mutation {
		return 0
	}
	visitedFragments := map[string]bool{}
	responseKeys := map[string]struct{}{}
	var collect func(ast.SelectionSet)
	collect = func(selections ast.SelectionSet) {
		for _, selection := range selections {
			switch selected := selection.(type) {
			case *ast.Field:
				if selected.Name == "submitForm" {
					key := selected.Alias
					if key == "" {
						key = selected.Name
					}
					responseKeys[key] = struct{}{}
				}
				collect(selected.SelectionSet)
			case *ast.InlineFragment:
				collect(selected.SelectionSet)
			case *ast.FragmentSpread:
				if visitedFragments[selected.Name] {
					continue
				}
				visitedFragments[selected.Name] = true
				if fragment := document.Fragments.ForName(selected.Name); fragment != nil {
					collect(fragment.SelectionSet)
				}
			}
		}
	}
	collect(operation.SelectionSet)
	return len(responseKeys)
}

func hashString(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func cacheKey(r *http.Request, siteID string, info graphQLCacheInfo) string {
	if strings.HasSuffix(r.URL.Path, "/graphql") {
		return fmt.Sprintf("graphql:%s:%s:%s:%s", siteID, info.OperationName, hashString(info.Query), info.VariablesHash)
	}
	return r.Method + " " + r.URL.String()
}

// protectedVary lists the request headers an API-key-protected response
// depends on.
const protectedVary = "Authorization, X-API-Key, Cookie"

func writeCacheHeaders(w http.ResponseWriter, policy *models.APICachePolicy, etag string, cacheStatus string, protected bool) {
	w.Header().Set("ETag", etag)
	if protected {
		w.Header().Set("Cache-Control", "private, no-store")
		if !slices.Contains(w.Header().Values("Vary"), protectedVary) {
			w.Header().Add("Vary", protectedVary)
		}
		w.Header().Set("X-Cache", cacheStatus)
		return
	}
	// Public responses may be stored, but every reuse must be revalidated with
	// the origin. The active-site gate runs before this middleware, so a site
	// deactivation cannot be bypassed by a response that a browser or shared
	// edge cache still considers fresh. The resolved policy continues to control
	// whether the response is cached and how long the origin cache retains it.
	w.Header().Set("Cache-Control", "public, no-cache, must-revalidate")
	w.Header().Set("X-Cache", cacheStatus)
}

func (cm *CacheMiddleware) InvalidateForSite(siteID string) {
	cm.policies.Invalidate(siteID)
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.generation++
	for key := range cm.sites[siteID] {
		cm.remove(cm.entries[key])
	}
}

// DropSite evicts a site's responses and metadata after another process
// changed either.
func (cm *CacheMiddleware) DropSite(siteID string) {
	InvalidatePublicSiteCache(siteID)
	services.InvalidateSiteLocaleCache(siteID)
	cm.InvalidateForSite(siteID)
}

func (cm *CacheMiddleware) Flush() {
	cm.policies.Invalidate("")
	cm.mu.Lock()
	cm.generation++
	clear(cm.entries)
	clear(cm.sites)
	cm.lru.Init()
	cm.bytes = 0
	cm.mu.Unlock()
	FlushPublicSiteCache()
	services.FlushSiteLocaleCache()
}
