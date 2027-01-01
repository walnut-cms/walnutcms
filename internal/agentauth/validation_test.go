package agentauth

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestValidateClientID(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{
		"https://app.example.com/oauth/client.json",
		"https://app.example.com/clients/",
	} {
		if _, err := ValidateClientID(valid); err != nil {
			t.Errorf("%s rejected: %v", valid, err)
		}
	}
	for _, invalid := range []string{
		"",
		"http://app.example.com/client.json",
		"https://app.example.com",
		"https://app.example.com/",
		"https://user:pass@app.example.com/client.json",
		"https://app.example.com/client.json#frag",
		"https://app.example.com/a/../client.json",
		"https://app.example.com/a/./client.json",
		"https://app.example.com//client.json",
		"custom-app:/client",
	} {
		if _, err := ValidateClientID(invalid); !errors.Is(err, ErrInvalidClient) {
			t.Errorf("%q accepted, err=%v", invalid, err)
		}
	}
}

func TestValidateRedirectURI(t *testing.T) {
	t.Parallel()
	for _, valid := range []string{"https://app.example.com/callback", "http://127.0.0.1:4545/cb", "http://localhost/cb", "http://[::1]:9/cb"} {
		if err := ValidateRedirectURI(valid); err != nil {
			t.Errorf("%s rejected: %v", valid, err)
		}
	}
	for _, invalid := range []string{"http://app.example.com/cb", "cursor://callback", "https://app.example.com/cb#x", "https:///cb", "not a url"} {
		if err := ValidateRedirectURI(invalid); err == nil {
			t.Errorf("%s accepted", invalid)
		}
	}
}

func TestAllowsRedirectMatchesExactlyExceptLoopbackPort(t *testing.T) {
	t.Parallel()
	metadata := ClientMetadata{RedirectURIs: []string{"https://app.example.com/cb", "http://127.0.0.1:3000/cb"}}
	cases := map[string]bool{
		"https://app.example.com/cb":       true,
		"https://app.example.com/cb/":      false,
		"https://app.example.com/cb?x=1":   false,
		"https://evil.example.com/cb":      false,
		"http://127.0.0.1:51234/cb":        true,
		"http://127.0.0.1:51234/other":     false,
		"http://localhost:3000/cb":         false,
		"http://127.0.0.1:51234/cb?extra=": false,
	}
	for redirect, want := range cases {
		if got := metadata.AllowsRedirect(redirect); got != want {
			t.Errorf("AllowsRedirect(%s) = %v, want %v", redirect, got, want)
		}
	}
}

func TestParseClientMetadata(t *testing.T) {
	t.Parallel()
	const id = "https://app.example.com/client.json"
	valid := `{"client_id":"` + id + `","client_name":"Example","client_uri":"javascript:alert(1)","redirect_uris":["https://app.example.com/cb"],"token_endpoint_auth_method":"none"}`
	metadata, err := ParseClientMetadata(id, []byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if metadata.ClientURI != "" {
		t.Errorf("non-https client_uri kept: %q", metadata.ClientURI)
	}
	if metadata.DisplayName() != "Example" {
		t.Errorf("display name %q", metadata.DisplayName())
	}
	for name, body := range map[string]string{
		"mismatched id":   `{"client_id":"https://other.example.com/client.json","redirect_uris":["https://app.example.com/cb"]}`,
		"secret":          `{"client_id":"` + id + `","client_secret":"s","redirect_uris":["https://app.example.com/cb"]}`,
		"confidential":    `{"client_id":"` + id + `","token_endpoint_auth_method":"client_secret_basic","redirect_uris":["https://app.example.com/cb"]}`,
		"no redirects":    `{"client_id":"` + id + `"}`,
		"custom scheme":   `{"client_id":"` + id + `","redirect_uris":["myapp://cb"]}`,
		"not json":        `<html>`,
		"plain http host": `{"client_id":"` + id + `","redirect_uris":["http://app.example.com/cb"]}`,
	} {
		if _, err := ParseClientMetadata(id, []byte(body)); !errors.Is(err, ErrInvalidClient) {
			t.Errorf("%s accepted, err=%v", name, err)
		}
	}
	long := ClientMetadata{ClientID: id, ClientName: strings.Repeat("a", 500)}
	if len(long.DisplayName()) != maxClientNameLength {
		t.Errorf("display name not truncated: %d", len(long.DisplayName()))
	}
	// 119 bytes, then a two-byte letter across the limit.
	split := ClientMetadata{ClientID: id, ClientName: strings.Repeat("a", 119) + "é and more"}
	if got := split.DisplayName(); got != strings.Repeat("a", 119) {
		t.Errorf("display name cut inside a character: %q", got)
	}
	if got := (&ClientMetadata{ClientID: id, ClientName: "Exam\x00ple"}).DisplayName(); got != "Example" {
		t.Errorf("display name kept a NUL character: %q", got)
	}
	unnamed := ClientMetadata{ClientID: id}
	if unnamed.DisplayName() != "app.example.com" {
		t.Errorf("unnamed display name %q", unnamed.DisplayName())
	}
}

func TestVerifyPKCE(t *testing.T) {
	t.Parallel()
	verifier := strings.Repeat("v", 43)
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	if !validCodeChallenge(challenge) {
		t.Fatal("S256 challenge rejected")
	}
	if !verifyPKCE(verifier, challenge) {
		t.Fatal("matching verifier rejected")
	}
	if verifyPKCE(strings.Repeat("w", 43), challenge) {
		t.Fatal("wrong verifier accepted")
	}
	if verifyPKCE("short", challenge) {
		t.Fatal("verifier below 43 characters accepted")
	}
	if validCodeChallenge(verifier + "=") {
		t.Fatal("malformed challenge accepted")
	}
}

func TestScopes(t *testing.T) {
	t.Parallel()
	if got := ParseScopes("content:publish bogus content:read content:read"); !reflect.DeepEqual(got, []string{ScopeContentRead, ScopeContentPublish}) {
		t.Errorf("ParseScopes = %v", got)
	}
	if got := NormalizeScopes(nil); len(got) != 0 {
		t.Errorf("NormalizeScopes(nil) = %v", got)
	}
	endpoints := NewEndpoints("https://cms.example.com/")
	if endpoints.Resource() != "https://cms.example.com/mcp" {
		t.Errorf("resource %q", endpoints.Resource())
	}
	if !endpoints.MatchesResource("https://cms.example.com/mcp") || endpoints.MatchesResource("https://cms.example.com/other") {
		t.Error("MatchesResource is wrong")
	}
}
