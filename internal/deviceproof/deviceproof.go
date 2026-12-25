package deviceproof

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
)

var ErrInvalidPublicKey = errors.New("invalid P-256 public key")

type PublicJWK struct {
	KTY string `json:"kty"`
	CRV string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// ParsePublicJWK validates and canonicalizes a P-256 public JWK. The
// thumbprint follows RFC 7638 so the same identifier can bind the session,
// access token, and per-request proof.
func ParsePublicJWK(raw json.RawMessage) (*ecdsa.PublicKey, string, string, error) {
	var jwk PublicJWK
	if len(raw) == 0 || json.Unmarshal(raw, &jwk) != nil {
		return nil, "", "", ErrInvalidPublicKey
	}
	if jwk.KTY != "EC" || jwk.CRV != "P-256" || jwk.X == "" || jwk.Y == "" {
		return nil, "", "", ErrInvalidPublicKey
	}

	xBytes, err := base64.RawURLEncoding.DecodeString(jwk.X)
	if err != nil || len(xBytes) != 32 {
		return nil, "", "", ErrInvalidPublicKey
	}
	yBytes, err := base64.RawURLEncoding.DecodeString(jwk.Y)
	if err != nil || len(yBytes) != 32 {
		return nil, "", "", ErrInvalidPublicKey
	}

	// ParseUncompressedPublicKey rejects points that are not on the curve.
	key, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), append(append([]byte{4}, xBytes...), yBytes...))
	if err != nil {
		return nil, "", "", ErrInvalidPublicKey
	}

	canonical := `{"crv":"P-256","kty":"EC","x":"` +
		jwk.X + `","y":"` + jwk.Y + `"}`
	sum := sha256.Sum256([]byte(canonical))
	thumbprint := base64.RawURLEncoding.EncodeToString(sum[:])

	stored, err := json.Marshal(PublicJWK{
		KTY: "EC",
		CRV: "P-256",
		X:   jwk.X,
		Y:   jwk.Y,
	})
	if err != nil {
		return nil, "", "", err
	}
	return key, string(stored), thumbprint, nil
}
