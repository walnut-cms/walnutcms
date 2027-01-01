package middleware

import (
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/walnut-cms/walnutcms/internal/handlers/response"
	"github.com/walnut-cms/walnutcms/internal/security/clientip"
)

const defaultMaxKeys = 10000

// rateLimiter is a process-local fixed-window limiter keyed by client IP.
// Limits multiply with replica count; production multi-replica deployments
// must add a shared edge/WAF/ingress limiter.
type rateLimiter struct {
	mu         sync.Mutex
	counters   map[string]*windowCounter
	max        int
	window     time.Duration
	maxKeys    int
	now        func() time.Time
	lastSweep  time.Time
	sweepEvery time.Duration
}

type windowCounter struct {
	count       int
	windowStart time.Time
}

type LimitResult struct {
	Allowed    bool
	Remaining  int
	Limit      int
	Reset      time.Time
	RetryAfter time.Duration
}

func newRateLimiter(max int, window time.Duration) *rateLimiter {
	return &rateLimiter{
		counters:   make(map[string]*windowCounter),
		max:        max,
		window:     window,
		maxKeys:    defaultMaxKeys,
		now:        time.Now,
		sweepEvery: time.Minute,
	}
}

func (rl *rateLimiter) allow(key string, now time.Time) LimitResult {
	return rl.allowN(key, 1, now)
}

// allowN counts n events for key, or none of them when they do not all fit.
func (rl *rateLimiter) allowN(key string, n int, now time.Time) LimitResult {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.Sub(rl.lastSweep) >= rl.sweepEvery {
		rl.sweepExpired(now)
		rl.lastSweep = now
	}

	result := LimitResult{Limit: rl.max}
	counter, ok := rl.counters[key]
	if !ok || now.Sub(counter.windowStart) >= rl.window {
		if !ok && len(rl.counters) >= rl.maxKeys {
			// Fail closed for unseen keys when at capacity.
			result.Allowed = false
			result.Remaining = 0
			result.Reset = now.Add(rl.window)
			result.RetryAfter = rl.window
			return result
		}
		counter = &windowCounter{windowStart: now}
		rl.counters[key] = counter
	}

	result.Reset = counter.windowStart.Add(rl.window)
	if counter.count+n > rl.max {
		result.Allowed = false
		result.Remaining = rl.max - counter.count
		result.RetryAfter = ceilDuration(result.Reset.Sub(now))
		return result
	}
	counter.count += n
	result.Allowed = true
	result.Remaining = rl.max - counter.count
	return result
}

// peek reports the limit state of key at now without counting an event. A
// key with no counter, or whose window has ended, has its whole budget.
func (rl *rateLimiter) peek(key string, now time.Time) LimitResult {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	result := LimitResult{Allowed: true, Limit: rl.max, Remaining: rl.max, Reset: now.Add(rl.window)}
	counter, ok := rl.counters[key]
	if !ok || now.Sub(counter.windowStart) >= rl.window {
		return result
	}
	result.Reset = counter.windowStart.Add(rl.window)
	result.Remaining = rl.max - counter.count
	if counter.count >= rl.max {
		result.Allowed = false
		result.Remaining = 0
		result.RetryAfter = ceilDuration(result.Reset.Sub(now))
	}
	return result
}

func (rl *rateLimiter) sweepExpired(now time.Time) {
	for k, c := range rl.counters {
		if now.Sub(c.windowStart) >= rl.window {
			delete(rl.counters, k)
		}
	}
}

func ceilDuration(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	secs := d / time.Second
	if d%time.Second != 0 {
		secs++
	}
	return secs * time.Second
}

var rateLimitingDisabled atomic.Bool

// SetRateLimitingForTests enables or disables rate limiting globally. Intended
// for use by the integration test harness only.
func SetRateLimitingForTests(enabled bool) {
	rateLimitingDisabled.Store(!enabled)
}

// RateLimit returns middleware that allows at most max requests per window from a
// single client IP. Exceeding the limit yields HTTP 429.
func RateLimit(max int, window time.Duration) func(http.Handler) http.Handler {
	return rateLimitBy(max, window, clientKey)
}

// RateLimitPerUser limits a signed-in user's requests, wherever they come
// from. It must run after JWTAuth; requests without a user fall back to the
// client IP.
func RateLimitPerUser(max int, window time.Duration) func(http.Handler) http.Handler {
	return rateLimitBy(max, window, func(r *http.Request) string {
		if user := GetUser(r.Context()); user != nil && user.ID != "" {
			return "user:" + user.ID
		}
		return clientKey(r)
	})
}

// rateLimitBy limits requests per key. An empty key is not limited; callers
// use that for requests the key function cannot attribute.
func rateLimitBy(max int, window time.Duration, keyFor func(*http.Request) string) func(http.Handler) http.Handler {
	limiter := newRateLimiter(max, window)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if rateLimitingDisabled.Load() {
				next.ServeHTTP(w, r)
				return
			}
			key := keyFor(r)
			if key == "" {
				next.ServeHTTP(w, r)
				return
			}
			result := limiter.allow(key, limiter.now())
			remaining := result.Remaining
			if remaining < 0 {
				remaining = 0
			}
			w.Header().Set("RateLimit-Limit", strconv.Itoa(result.Limit))
			w.Header().Set("RateLimit-Remaining", strconv.Itoa(remaining))
			w.Header().Set("RateLimit-Reset", strconv.FormatInt(result.Reset.Unix(), 10))
			if !result.Allowed {
				retrySecs := int(result.RetryAfter / time.Second)
				if retrySecs < 1 {
					retrySecs = 1
				}
				w.Header().Set("Retry-After", strconv.Itoa(retrySecs))
				response.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many requests. Please try again later.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// GraphQLRateLimit isolates public form submissions from ordinary GraphQL
// queries so query traffic cannot consume the form anti-abuse budget (or vice
// versa). Both buckets remain process-local by design. The form bucket counts
// requests, so an operation may submit at most one form; otherwise aliases
// would multiply submissions past the budget, unlike the REST endpoint.
//
// It runs after API-key authentication and the response cache: cache hits
// cost no resolver work and are not counted, and queries with a valid site
// API key are trusted server traffic and skip the query bucket. Form
// submissions are always counted.
func GraphQLRateLimit(queryMax, formMax int, window time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		queryHandler := RateLimit(queryMax, window)(next)
		formHandler := RateLimit(formMax, window)(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			info := inspectGraphQLRequest(r)
			if info.SubmitForms > 1 {
				response.Error(w, http.StatusBadRequest, "invalid_request", "Only one form submission is allowed per request.")
				return
			}
			if info.SubmitForms == 1 {
				formHandler.ServeHTTP(w, r)
				return
			}
			if _, authenticated := r.Context().Value(APIKeyContextKey).(*APIKeyInfo); authenticated {
				next.ServeHTTP(w, r)
				return
			}
			queryHandler.ServeHTTP(w, r)
		})
	}
}

func clientKey(r *http.Request) string {
	if ip := clientip.FromRequest(r); ip != "" {
		return ip
	}
	return r.RemoteAddr
}

// KeyedLimiter is the process-local fixed-window limiter for callers that are
// not HTTP middleware, such as per-connection limits on MCP tool calls.
type KeyedLimiter struct {
	limiter *rateLimiter
}

func NewKeyedLimiter(max int, window time.Duration) *KeyedLimiter {
	return &KeyedLimiter{limiter: newRateLimiter(max, window)}
}

func (l *KeyedLimiter) Allow(key string) LimitResult {
	return l.AllowN(key, 1)
}

// AllowN counts n events for key, or none of them when they do not all fit.
func (l *KeyedLimiter) AllowN(key string, n int) LimitResult {
	if rateLimitingDisabled.Load() {
		return LimitResult{Allowed: true, Limit: l.limiter.max, Remaining: l.limiter.max}
	}
	return l.limiter.allowN(key, n, l.limiter.now())
}

// Peek reports whether key still has budget in its current window without
// counting an event, for limits that count only some outcomes, such as
// failed authentication.
func (l *KeyedLimiter) Peek(key string) LimitResult {
	if rateLimitingDisabled.Load() {
		return LimitResult{Allowed: true, Limit: l.limiter.max, Remaining: l.limiter.max}
	}
	return l.limiter.peek(key, l.limiter.now())
}
