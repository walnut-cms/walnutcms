package systemupdate

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

func TestManifestFetcherVerifiesSignedSameOriginManifest(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var manifestBody []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/stable/update.json":
			_, _ = w.Write([]byte(`{"version":"v1.2.3"}`))
		case "/releases/v1.2.3/update.json":
			_, _ = w.Write(manifestBody)
		case "/releases/v1.2.3/update.json.sig":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, manifestBody))))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	manifest := validManifest(server.URL)
	manifest.ReleaseNotesURL = "https://github.com/walnut-cms/walnutcms/releases/tag/v1.2.3"
	manifestBody, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := ManifestFetcher{BaseURL: server.URL, PublicKey: publicKey, AllowInsecure: true}
	got, err := fetcher.Fetch(context.Background(), releaseversion.ChannelStable)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Version != manifest.Version {
		t.Fatalf("Fetch() version = %q, want %q", got.Version, manifest.Version)
	}
	if got.ReleaseNotesURL != manifest.ReleaseNotesURL {
		t.Fatalf("Fetch() release notes URL = %q, want %q", got.ReleaseNotesURL, manifest.ReleaseNotesURL)
	}
}

func TestManifestFetcherRejectsTamperingAndForeignArtifacts(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := validManifest("http://updates.example.test")
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	signature := ed25519.Sign(privateKey, body)
	tampered := append([]byte(nil), body...)
	tampered[len(tampered)-2] ^= 1

	tests := []struct {
		name      string
		body      []byte
		signature []byte
		want      string
	}{
		{name: "tampered", body: tampered, signature: signature, want: "signature verification failed"},
		{name: "foreign artifact", body: foreignArtifactBody(t, manifest), signature: nil, want: "must use the update manifest authority"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			testSignature := test.signature
			if testSignature == nil {
				testSignature = ed25519.Sign(privateKey, test.body)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, ".sig") {
					_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(testSignature)))
					return
				}
				_, _ = w.Write(test.body)
			}))
			defer server.Close()
			// Rewrite only the trusted origin fields used by the otherwise-valid fixture.
			trustedBody := strings.ReplaceAll(string(test.body), "http://updates.example.test", server.URL)
			if test.name == "foreign artifact" {
				test.body = []byte(trustedBody)
				testSignature = ed25519.Sign(privateKey, test.body)
			}
			fetcher := ManifestFetcher{BaseURL: server.URL, PublicKey: publicKey, AllowInsecure: true}
			_, fetchErr := fetcher.FetchVersion(context.Background(), manifest.Version)
			if fetchErr == nil || !strings.Contains(fetchErr.Error(), test.want) {
				t.Fatalf("Fetch() error = %v, want containing %q", fetchErr, test.want)
			}
		})
	}
}

func TestLoadPublicKeyPEMAndVersionComparison(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(publicKey)
	if err != nil {
		t.Fatal(err)
	}
	encoded := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	loaded, err := LoadPublicKeyPEM(encoded)
	if err != nil || !publicKey.Equal(loaded) {
		t.Fatalf("LoadPublicKeyPEM() = %v, %v", loaded, err)
	}
	comparison, err := releaseversion.Compare("v1.9.9", "v1.10.0")
	if err != nil || comparison != -1 {
		t.Fatalf("Compare() = %d, %v", comparison, err)
	}
}

func TestManifestFetcherRejectsCrossAuthorityRedirect(t *testing.T) {
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{}`))
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+r.URL.Path, http.StatusFound)
	}))
	defer source.Close()

	fetcher := ManifestFetcher{BaseURL: source.URL, PublicKey: publicKey, AllowInsecure: true}
	_, fetchErr := fetcher.Fetch(context.Background(), releaseversion.ChannelStable)
	if fetchErr == nil || !strings.Contains(fetchErr.Error(), "untrusted authority") {
		t.Fatalf("Fetch() error = %v, want untrusted authority", fetchErr)
	}
}

func TestManifestFetcherPinsStablePointerToImmutableRelease(t *testing.T) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var oldBody []byte
	stableSignatureRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/stable/update.json":
			// Promotion can happen immediately after discovery without changing the
			// immutable release selected by this response.
			_, _ = w.Write([]byte(`{"version":"v1.2.3"}`))
		case "/v1/stable/update.json.sig":
			stableSignatureRequests++
			http.Error(w, "mutable signatures must not be fetched", http.StatusInternalServerError)
		case "/releases/v1.2.3/update.json":
			_, _ = w.Write(oldBody)
		case "/releases/v1.2.3/update.json.sig":
			_, _ = w.Write([]byte(base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, oldBody))))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	manifest := validManifest(server.URL)
	oldBody, err = json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	fetcher := ManifestFetcher{BaseURL: server.URL, PublicKey: publicKey, AllowInsecure: true}
	got, err := fetcher.Fetch(context.Background(), releaseversion.ChannelStable)
	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}
	if got.Version != "v1.2.3" {
		t.Fatalf("Fetch() version = %q, want v1.2.3", got.Version)
	}
	if stableSignatureRequests != 0 {
		t.Fatalf("Fetch() requested the mutable stable signature %d times", stableSignatureRequests)
	}
}

// Upgrade execution now requires an actor-bound, state-bound plan. The old
// expected-version-only endpoint must not enter maintenance or fetch a release.
func TestLegacyApplyCannotBypassReviewedPlan(t *testing.T) {
	agent := &Agent{config: AgentConfig{CurrentVersion: "v1.1.0"}, status: Status{Supported: true, Phase: PhaseAvailable}}
	response := httptest.NewRecorder()
	agent.Handler().ServeHTTP(response, newApplyRequest("v1.2.0"))
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "release_plan_required") {
		t.Fatalf("legacy request bypassed review: %d %s", response.Code, response.Body.String())
	}
	if agent.status.Active() {
		t.Fatal("unreviewed operation started")
	}
}

func newApplyRequest(expectedVersion string) *http.Request {
	body := `{"expected_version":"` + expectedVersion + `"}`
	return httptest.NewRequest(http.MethodPost, "/v1/apply", strings.NewReader(body))
}

func validManifest(baseURL string) Manifest {
	return validManifestVersion(baseURL, "v1.2.3")
}

func validManifestVersion(baseURL, version string) Manifest {
	return Manifest{
		SchemaVersion: 1, Channel: "stable", Version: version,
		PublishedAt:            time.Now().UTC().Add(-time.Hour),
		ReleaseNotesURL:        baseURL + "/releases/" + version,
		ReleaseBaseURL:         baseURL + "/releases/" + version,
		DatabaseBackupRequired: true, EstimatedDowntimeSeconds: 60,
		Artifacts: map[string]Artifact{
			"walnutcms_linux_amd64": {
				Filename: "walnutcms_linux_amd64.tar.gz", URL: baseURL + "/releases/" + version + "/walnutcms_linux_amd64.tar.gz",
				Size: 10, SHA256: strings.Repeat("a", 64),
			},
			"walnutcms_deploy": {
				Filename: "walnutcms_deploy.tar.gz", URL: baseURL + "/releases/" + version + "/walnutcms_deploy.tar.gz",
				Size: 10, SHA256: strings.Repeat("b", 64),
			},
		},
	}
}

func foreignArtifactBody(t *testing.T, manifest Manifest) []byte {
	t.Helper()
	artifact := manifest.Artifacts["walnutcms_deploy"]
	artifact.URL = "http://evil.example/deploy.tar.gz"
	manifest.Artifacts["walnutcms_deploy"] = artifact
	body, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	return body
}
