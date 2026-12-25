package systemupdate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/walnut-cms/walnutcms/internal/releaseversion"
)

// errReleaseSourceUnavailable marks failures to reach the release publication
// service or container registry, as opposed to content that failed
// verification. Only these may fall back to locally held signed copies.
var errReleaseSourceUnavailable = errors.New("release source is unreachable")

// errNotPublished marks a release file the publication service does not have,
// such as the stable pointer before the first stable release.
var errNotPublished = errors.New("release file is not published")

func unavailableStatus(code int) bool {
	return code >= 500 || code == http.StatusTooManyRequests
}

// ManifestFetcher reads signed releases from the publication service at
// BaseURL:
//
//	v1/<channel>/update.json        newest version of a release channel
//	v1/releases.json                every published version
//	releases/<version>/update.json  signed manifest of one release
type ManifestFetcher struct {
	BaseURL       string
	PublicKey     ed25519.PublicKey
	HTTPClient    *http.Client
	AllowInsecure bool
}

func (f ManifestFetcher) FetchVersion(ctx context.Context, version string) (Manifest, error) {
	if _, err := releaseversion.Parse(version); err != nil {
		return Manifest{}, err
	}
	client, err := f.client()
	if err != nil {
		return Manifest{}, err
	}
	return f.fetchVersion(ctx, client, version)
}

func LoadPublicKeyPEM(data []byte) (ed25519.PublicKey, error) {
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil, errors.New("update public key must contain exactly one PEM block")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("parse update public key: %w", err)
	}
	key, ok := parsed.(ed25519.PublicKey)
	if !ok || len(key) != ed25519.PublicKeySize {
		return nil, errors.New("update public key must be Ed25519")
	}
	return key, nil
}

// Fetch returns the newest release of a channel. It reports errNotPublished
// only when the channel has no release yet.
func (f ManifestFetcher) Fetch(ctx context.Context, channel string) (Manifest, error) {
	pointerURL, err := f.fileURL("v1", channel, "update.json")
	if err != nil {
		return Manifest{}, err
	}
	client, err := f.client()
	if err != nil {
		return Manifest{}, err
	}
	pointerBody, err := fetchBounded(ctx, client, pointerURL.String(), MaxChannelPointerBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("download %s release pointer: %w", channel, err)
	}
	decoder := json.NewDecoder(bytes.NewReader(pointerBody))
	decoder.DisallowUnknownFields()
	var pointer ChannelPointer
	if err := decoder.Decode(&pointer); err != nil {
		return Manifest{}, fmt.Errorf("decode %s release pointer: %w", channel, err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return Manifest{}, fmt.Errorf("decode %s release pointer: %w", channel, err)
	}
	if _, err := releaseversion.Parse(pointer.Version); err != nil {
		return Manifest{}, fmt.Errorf("invalid %s release pointer version: %w", channel, err)
	}
	// The beta channel may point at a stable release that superseded every
	// beta; the stable channel never points at a beta.
	if channel == releaseversion.ChannelStable && releaseversion.Channel(pointer.Version) != releaseversion.ChannelStable {
		return Manifest{}, fmt.Errorf("stable release pointer selects the pre-release %s", pointer.Version)
	}
	manifest, err := f.fetchVersion(ctx, client, pointer.Version)
	if errors.Is(err, errNotPublished) {
		return Manifest{}, fmt.Errorf("the newest %s release %s is incomplete: %v", channel, pointer.Version, err)
	}
	return manifest, err
}

// PublishedReleases lists every published version, newest first. The list is
// discovery only: planning a release still verifies its signed manifest.
func (f ManifestFetcher) PublishedReleases(ctx context.Context) ([]PublishedRelease, error) {
	indexURL, err := f.fileURL("v1", "releases.json")
	if err != nil {
		return nil, err
	}
	client, err := f.client()
	if err != nil {
		return nil, err
	}
	body, err := fetchBounded(ctx, client, indexURL.String(), MaxManifestBytes)
	if err != nil {
		return nil, fmt.Errorf("download release list: %w", err)
	}
	var index ReleaseIndex
	if err := json.Unmarshal(body, &index); err != nil {
		return nil, fmt.Errorf("decode release list: %w", err)
	}
	for _, release := range index.Releases {
		if _, err := releaseversion.Parse(release.Version); err != nil {
			return nil, fmt.Errorf("invalid release list: %w", err)
		}
	}
	sort.SliceStable(index.Releases, func(i, j int) bool {
		comparison, _ := releaseversion.Compare(index.Releases[i].Version, index.Releases[j].Version)
		return comparison > 0
	})
	return index.Releases, nil
}

func (f ManifestFetcher) fileURL(elements ...string) (*url.URL, error) {
	base, err := f.validURL(f.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("invalid release service URL: %w", err)
	}
	return base.JoinPath(elements...), nil
}

func (f ManifestFetcher) client() (*http.Client, error) {
	if len(f.PublicKey) != ed25519.PublicKeySize {
		return nil, errors.New("update signing public key is not configured")
	}
	if f.HTTPClient != nil {
		return f.HTTPClient, nil
	}
	return &http.Client{Timeout: 20 * time.Second}, nil
}

func (f ManifestFetcher) fetchVersion(ctx context.Context, client *http.Client, version string) (Manifest, error) {
	manifestURL, err := f.fileURL("releases", version, "update.json")
	if err != nil {
		return Manifest{}, err
	}
	body, err := fetchBounded(ctx, client, manifestURL.String(), MaxManifestBytes)
	if err != nil {
		return Manifest{}, fmt.Errorf("download update manifest: %w", err)
	}
	signatureBody, err := fetchBounded(ctx, client, manifestURL.String()+".sig", 4096)
	if err != nil {
		return Manifest{}, fmt.Errorf("download update manifest signature: %w", err)
	}
	return f.verifySignedManifest(body, signatureBody, version)
}

// verifySignedManifest authenticates manifest bytes obtained from any source
// (the update service, a recovery archive or the installed release history)
// with the same checks as a download from the publication service.
func (f ManifestFetcher) verifySignedManifest(body, signatureBody []byte, version string) (Manifest, error) {
	manifestURL, err := f.fileURL("releases", version, "update.json")
	if err != nil {
		return Manifest{}, err
	}
	signature, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signatureBody)))
	if err != nil || len(signature) != ed25519.SignatureSize {
		return Manifest{}, errors.New("update manifest signature is malformed")
	}
	if !ed25519.Verify(f.PublicKey, body, signature) {
		return Manifest{}, errors.New("update manifest signature verification failed")
	}

	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var manifest Manifest
	if err := decoder.Decode(&manifest); err != nil {
		return Manifest{}, fmt.Errorf("decode update manifest: %w", err)
	}
	if err := ensureJSONEOF(decoder); err != nil {
		return Manifest{}, err
	}
	if err := f.validateManifest(manifest, manifestURL); err != nil {
		return Manifest{}, err
	}
	if manifest.Version != version {
		return Manifest{}, fmt.Errorf("signed update manifest version %s does not match requested release %s", manifest.Version, version)
	}
	manifest.SignedBody = append([]byte(nil), body...)
	manifest.SignatureBase64 = strings.TrimSpace(string(signatureBody))
	return manifest, nil
}

func (f ManifestFetcher) validateManifest(manifest Manifest, manifestURL *url.URL) error {
	if manifest.SchemaVersion != ManifestSchema {
		return fmt.Errorf("unsupported update manifest schema %d", manifest.SchemaVersion)
	}
	if _, err := releaseversion.Parse(manifest.Version); err != nil {
		return fmt.Errorf("invalid release version: %w", err)
	}
	if channel := releaseversion.Channel(manifest.Version); manifest.Channel != channel {
		return fmt.Errorf("update manifest channel for %s must be %s", manifest.Version, channel)
	}
	if manifest.MinimumSourceVersion != "" {
		if _, err := releaseversion.Parse(manifest.MinimumSourceVersion); err != nil {
			return fmt.Errorf("invalid minimum source version: %w", err)
		}
	}
	if manifest.PublishedAt.IsZero() {
		return errors.New("update manifest published_at is required")
	}
	if manifest.PublishedAt.After(time.Now().Add(24 * time.Hour)) {
		return errors.New("update manifest published_at is unreasonably far in the future")
	}
	if !manifest.DatabaseBackupRequired {
		return errors.New("updates must require a pre-update database backup")
	}
	if manifest.EstimatedDowntimeSeconds < 0 || manifest.EstimatedDowntimeSeconds > 86400 {
		return errors.New("estimated downtime must be between 0 and 86400 seconds")
	}
	base, err := f.validURL(manifest.ReleaseBaseURL)
	if err != nil {
		return fmt.Errorf("invalid release_base_url: %w", err)
	}
	if !sameAuthority(manifestURL, base) {
		return errors.New("release_base_url must use the update manifest authority")
	}
	if manifest.ReleaseNotesURL != "" {
		if _, err := f.validURL(manifest.ReleaseNotesURL); err != nil {
			return errors.New("release_notes_url is invalid")
		}
	}
	if len(manifest.Artifacts) == 0 {
		return errors.New("update manifest contains no artifacts")
	}
	seenFilenames := make(map[string]bool, len(manifest.Artifacts))
	for name, artifact := range manifest.Artifacts {
		if strings.TrimSpace(name) == "" || artifact.Filename == "" {
			return errors.New("update artifact name and filename are required")
		}
		if artifact.Filename != pathBase(artifact.Filename) || strings.ContainsAny(artifact.Filename, `/\\`) {
			return fmt.Errorf("update artifact %s has an unsafe filename", name)
		}
		if seenFilenames[artifact.Filename] {
			return fmt.Errorf("duplicate update artifact filename %s", artifact.Filename)
		}
		seenFilenames[artifact.Filename] = true
		artifactURL, err := f.validURL(artifact.URL)
		if err != nil || !sameAuthority(manifestURL, artifactURL) {
			return fmt.Errorf("update artifact %s must use the update manifest authority", name)
		}
		if artifact.Size <= 0 || artifact.Size > 2<<30 {
			return fmt.Errorf("update artifact %s has an invalid size", name)
		}
		digest, err := hex.DecodeString(artifact.SHA256)
		if err != nil || len(digest) != 32 || strings.ToLower(artifact.SHA256) != artifact.SHA256 {
			return fmt.Errorf("update artifact %s has an invalid SHA-256 digest", name)
		}
	}
	return nil
}

func (f ManifestFetcher) validURL(raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.User != nil {
		return nil, errors.New("URL must be absolute and must not contain userinfo")
	}
	if parsed.Fragment != "" {
		return nil, errors.New("URL fragments are not allowed")
	}
	if parsed.Scheme != "https" && !(f.AllowInsecure && parsed.Scheme == "http") {
		return nil, errors.New("URL must use HTTPS")
	}
	return parsed, nil
}

func fetchBounded(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	requestedURL, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errReleaseSourceUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.Request == nil || resp.Request.URL == nil || !sameAuthority(requestedURL, resp.Request.URL) {
		return nil, errors.New("response redirected to an untrusted authority")
	}
	if unavailableStatus(resp.StatusCode) {
		return nil, fmt.Errorf("%w: HTTP status %d", errReleaseSourceUnavailable, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("%w: HTTP status %d", errNotPublished, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}
	reader := io.LimitReader(resp.Body, limit+1)
	body, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, errors.New("response exceeds the allowed size")
	}
	return body, nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("update manifest contains multiple JSON values")
		}
		return fmt.Errorf("decode update manifest trailer: %w", err)
	}
	return nil
}

func sameAuthority(left, right *url.URL) bool {
	return strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Host, right.Host)
}

func pathBase(value string) string {
	parts := strings.Split(strings.ReplaceAll(value, "\\", "/"), "/")
	return parts[len(parts)-1]
}
