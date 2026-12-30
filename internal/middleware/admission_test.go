package middleware

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func newTestAdmission(turns int, wait time.Duration) *PublicAdmission {
	admission := NewPublicAdmission(turns + dashboardConnections)
	admission.maxWait = wait
	return admission
}

func serve(handler http.Handler, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestPublicAdmissionKeepsConnectionsForTheDashboard(t *testing.T) {
	for connections, want := range map[int]int{0: 1, 1: 1, 3: 1, 8: 6, 25: 23} {
		if got := cap(NewPublicAdmission(connections).turns); got != want {
			t.Errorf("%d connections allow %d public requests at once, want %d", connections, got, want)
		}
	}
}

func TestPublicAdmissionAsksExtraRequestsToTryAgain(t *testing.T) {
	admission := newTestAdmission(1, 20*time.Millisecond)
	working, finish := make(chan struct{}), make(chan struct{})
	handler := admission.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !takeTurn(w, r) {
			return
		}
		if r.URL.Path == "/slow" {
			close(working)
			<-finish
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	var first *httptest.ResponseRecorder
	var group sync.WaitGroup
	group.Go(func() { first = serve(handler, httptest.NewRequest("GET", "/slow", nil)) })
	<-working

	refused := serve(handler, httptest.NewRequest("GET", "/", nil))
	if refused.Code != http.StatusServiceUnavailable || refused.Header().Get("Retry-After") == "" ||
		refused.Header().Get("Cache-Control") != "no-store" || !strings.Contains(refused.Body.String(), "server_busy") {
		t.Fatalf("extra request = %d %v %s", refused.Code, refused.Header(), refused.Body.String())
	}

	admission.maxWait = time.Minute
	admission.maxWaiting = 0
	if full := serve(handler, httptest.NewRequest("GET", "/", nil)); full.Code != http.StatusServiceUnavailable {
		t.Fatalf("a request beyond the queue = %d", full.Code)
	}

	admission.maxWaiting = 1
	var queued *httptest.ResponseRecorder
	group.Go(func() { queued = serve(handler, httptest.NewRequest("GET", "/", nil)) })
	for admission.waiting.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	close(finish)
	group.Wait()
	if first.Code != http.StatusNoContent || queued.Code != http.StatusNoContent {
		t.Fatalf("admitted requests = %d and %d", first.Code, queued.Code)
	}
	if len(admission.turns) != 0 || admission.waiting.Load() != 0 {
		t.Fatalf("%d turns and %d waiters leaked", len(admission.turns), admission.waiting.Load())
	}
}

func TestPublicTurnEndsWhenTheResponseStarts(t *testing.T) {
	admission := newTestAdmission(1, 20*time.Millisecond)
	sending, finish := make(chan struct{}), make(chan struct{})
	handler := admission.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !takeTurn(w, r) {
			return
		}
		_, _ = w.Write([]byte("body"))
		if r.URL.Path == "/slow-client" {
			close(sending)
			<-finish
		}
	}))
	var group sync.WaitGroup
	group.Go(func() { serve(handler, httptest.NewRequest("GET", "/slow-client", nil)) })
	<-sending
	if next := serve(handler, httptest.NewRequest("GET", "/", nil)); next.Code != http.StatusOK {
		t.Errorf("a slow client held up the next request: %d", next.Code)
	}
	close(finish)
	group.Wait()
}

// blockedBody is an upload whose client stalls until release is closed.
type blockedBody struct{ reading, release chan struct{} }

func (b blockedBody) Read([]byte) (int, error) {
	close(b.reading)
	<-b.release
	return 0, http.ErrBodyReadAfterClose
}

func TestPublicTurnIsNotHeldDuringAnUpload(t *testing.T) {
	for name, inner := range map[string]func(http.Handler) http.Handler{"form": TakeTurnAfterBody, "graphql": InspectGraphQL} {
		t.Run(name, func(t *testing.T) {
			admission := newTestAdmission(1, 20*time.Millisecond)
			ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
			handler := admission.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if takeTurn(w, r) {
					inner(ok).ServeHTTP(w, r)
				}
			}))
			body := blockedBody{make(chan struct{}), make(chan struct{})}
			var group sync.WaitGroup
			group.Go(func() { serve(handler, httptest.NewRequest("POST", "/", body)) })
			<-body.reading
			if next := serve(handler, httptest.NewRequest("POST", "/", strings.NewReader("{}"))); next.Code != http.StatusNoContent {
				t.Errorf("a stalled upload held up the next request: %d", next.Code)
			}
			close(body.release)
			group.Wait()
		})
	}
}

func TestTakeTurnAfterBodyRefusesOversizedBodies(t *testing.T) {
	handler := LimitRequestBody(4)(TakeTurnAfterBody(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("an oversized body reached the handler")
	})))
	request := httptest.NewRequest("POST", "/", strings.NewReader("oversized"))
	request.ContentLength = -1
	if got := serve(handler, request); got.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status = %d", got.Code)
	}
}
