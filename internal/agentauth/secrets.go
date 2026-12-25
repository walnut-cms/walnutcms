package agentauth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"regexp"
	"strings"
	"time"
)

// Lifetimes the operator agreed on: short access tokens, refresh tokens that
// lapse after 30 idle days, and a hard 90-day limit before the user must
// approve the app again.
const (
	AccessTokenLifetime          = 30 * time.Minute
	RefreshTokenIdleLifetime     = 30 * 24 * time.Hour
	GrantLifetime                = 90 * 24 * time.Hour
	AuthorizationRequestLifetime = 10 * time.Minute
	AuthorizationCodeLifetime    = time.Minute
	// RefreshReuseGracePeriod is how long after its first use a refresh
	// token may be presented again without ending the connection, for
	// clients that refresh from several parallel requests.
	RefreshReuseGracePeriod = 30 * time.Second
)

const (
	accessTokenPrefix       = "cmsat_"
	refreshTokenPrefix      = "cmsrt_"
	authorizationCodePrefix = "cmsac_"
)

var codeVerifierPattern = regexp.MustCompile(`^[A-Za-z0-9\-._~]{43,128}$`)
var codeChallengePattern = regexp.MustCompile(`^[A-Za-z0-9\-_]{43}$`)

func newSecret(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func HashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// IsAccessToken reports whether value has the access token shape, so other
// credential types are rejected before any database work.
func IsAccessToken(value string) bool {
	return strings.HasPrefix(value, accessTokenPrefix) && len(value) > len(accessTokenPrefix)
}

func validCodeChallenge(challenge string) bool {
	return codeChallengePattern.MatchString(challenge)
}

func verifyPKCE(verifier, challenge string) bool {
	if !codeVerifierPattern.MatchString(verifier) {
		return false
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	return subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) == 1
}
