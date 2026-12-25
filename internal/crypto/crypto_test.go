package crypto

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestEncryptDecryptRoundTrip(t *testing.T) {
	Init("unit-test-encryption-key-32chars!!")
	ciphertext, err := EncryptString("super-secret")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(ciphertext, encPrefix) {
		t.Fatalf("ciphertext missing prefix: %q", ciphertext)
	}
	if strings.Contains(ciphertext, "super-secret") {
		t.Fatal("plaintext leaked into ciphertext")
	}
	plain, err := DecryptString(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "super-secret" {
		t.Fatalf("got %q", plain)
	}
}

func TestEncryptIsIdempotent(t *testing.T) {
	Init("unit-test-encryption-key-32chars!!")
	first, err := EncryptString("once")
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncryptString(first)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("double-encrypt changed ciphertext")
	}
}

func TestEncryptRequiresInit(t *testing.T) {
	previous := key
	t.Cleanup(func() { key = previous })
	key = nil
	if _, err := EncryptString("x"); err != ErrNotInitialized {
		t.Fatalf("expected ErrNotInitialized, got %v", err)
	}
	if _, err := DecryptString(encPrefix + "abc"); err != ErrNotInitialized {
		t.Fatalf("expected ErrNotInitialized on decrypt, got %v", err)
	}
}

func TestDecryptPassesLegacyPlaintext(t *testing.T) {
	Init("unit-test-encryption-key-32chars!!")
	got, err := DecryptString("legacy-plain")
	if err != nil {
		t.Fatal(err)
	}
	if got != "legacy-plain" {
		t.Fatalf("got %q", got)
	}
}

func TestMapEncryptionAuthenticatesSecrets(t *testing.T) {
	const secret = "plugin-map-test-key"
	values := map[string]string{"access_key": "secret", "unicode": "日本語"}
	first, err := EncryptMap(secret, values)
	if err != nil {
		t.Fatal(err)
	}
	second, err := EncryptMap(secret, values)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("encryption reused a nonce")
	}
	got, err := DecryptMap(secret, first)
	if err != nil || !reflect.DeepEqual(got, values) {
		t.Fatalf("round trip: %v, %v", got, err)
	}
	if _, err := DecryptMap("wrong-key", first); err == nil {
		t.Fatal("accepted wrong key")
	}
	blob, err := base64.StdEncoding.DecodeString(first)
	if err != nil {
		t.Fatal(err)
	}
	blob[len(blob)-1] ^= 1
	for _, input := range []string{"not base64!", "AA==", base64.StdEncoding.EncodeToString(blob)} {
		if _, err := DecryptMap(secret, input); err == nil {
			t.Fatalf("accepted invalid ciphertext %q", input)
		}
	}
}
