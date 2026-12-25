package passwords

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

func TestValidate(t *testing.T) {
	t.Parallel()

	if err := Validate("correct-horse-battery"); err != nil {
		t.Fatalf("expected valid passphrase: %v", err)
	}
	if !errors.Is(Validate("short"), ErrTooShort) {
		t.Fatal("expected ErrTooShort")
	}
	if !errors.Is(Validate(strings.Repeat("a", maxCodePoints+1)), ErrTooLong) {
		t.Fatal("expected ErrTooLong for too many code points")
	}
	if err := Validate(string([]byte{0xff, 0xfe}) + strings.Repeat("a", 20)); !errors.Is(err, ErrInvalidUTF8) {
		t.Fatalf("expected ErrInvalidUTF8, got %v", err)
	}
	if !errors.Is(Validate(strings.Repeat("a", maxUTF8Bytes+1)), ErrTooLong) {
		t.Fatal("expected ErrTooLong for oversized UTF-8 payload")
	}
}

func TestValidateRejectsCommonPasswords(t *testing.T) {
	t.Parallel()
	loadCommon()
	for pw := range commonSet {
		if utf8.RuneCountInString(pw) >= minCodePoints {
			if !errors.Is(Validate(pw), ErrCommonPassword) {
				t.Fatalf("expected ErrCommonPassword for blocklist entry %q", pw)
			}
			return
		}
	}
	t.Fatal("could not find a long enough common password for the test")
}

func TestHashAndVerifyArgon2id(t *testing.T) {
	t.Parallel()
	const password = "correct-horse-battery"
	hash, err := Hash(password)
	if err != nil {
		t.Fatalf("Hash: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("unexpected hash prefix: %q", hash)
	}
	ok, err := Verify(hash, password)
	if err != nil || !ok {
		t.Fatalf("Verify failed: ok=%v err=%v", ok, err)
	}
	ok, err = Verify(hash, "wrong-password-here")
	if err != nil {
		t.Fatalf("Verify wrong password: %v", err)
	}
	if ok {
		t.Fatal("expected mismatch")
	}
}

func TestVerifyRejectsLegacyBcrypt(t *testing.T) {
	t.Parallel()
	if _, err := Verify("$2b$12$legacy-hash", "correct-horse-battery"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected bcrypt to be unsupported, got %v", err)
	}
}

func TestVerifyMalformedAndUnsupported(t *testing.T) {
	t.Parallel()
	if _, err := Verify("", "x"); !errors.Is(err, ErrMalformedHash) {
		t.Fatalf("expected malformed empty hash, got %v", err)
	}
	if _, err := Verify("$unknown$v=1$x$y", "x"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("expected unsupported, got %v", err)
	}
	if _, err := Verify("$argon2id$v=19$m=19456,t=2,p=1$notbase64", "x"); !errors.Is(err, ErrMalformedHash) {
		t.Fatalf("expected malformed argon2, got %v", err)
	}
	if _, err := Verify("$argon2id$v=19$m=65536,t=3,p=2$c2FsdA$aGFzaA", "x"); !errors.Is(err, ErrMalformedHash) {
		t.Fatalf("expected a short salt and key to be malformed, got %v", err)
	}
	for _, cost := range []string{
		"m=4096,t=2,p=1", "m=1048576,t=2,p=1", "m=19456,t=0,p=1", "m=19456,t=50,p=1", "m=19456,t=2,p=0", "m=19456,t=2,p=64",
	} {
		hash := strings.Replace(DummyHash, "m=19456,t=2,p=1", cost, 1)
		if _, err := Verify(hash, "x"); !errors.Is(err, ErrUnsupported) {
			t.Fatalf("expected cost %q to be unsupported, got %v", cost, err)
		}
	}
}

func TestVerifyAcceptsAnotherCost(t *testing.T) {
	t.Parallel()
	const password = "correct-horse-battery"
	salt := []byte("0123456789abcdef0123456789abcdef")
	key := argon2.IDKey([]byte(password), salt, 3, 32*1024, 2, 64)
	encode := base64.RawStdEncoding.EncodeToString
	hash := fmt.Sprintf("$argon2id$v=%d$m=%d,t=3,p=2$%s$%s", argon2.Version, 32*1024, encode(salt), encode(key))
	if ok, err := Verify(hash, password); err != nil || !ok {
		t.Fatalf("a hash with another cost must verify: ok=%v err=%v", ok, err)
	}
	if ok, err := Verify(hash, "wrong-password-here"); err != nil || ok {
		t.Fatalf("wrong password: ok=%v err=%v", ok, err)
	}
}

func TestDummyHashVerifies(t *testing.T) {
	t.Parallel()
	ok, err := Verify(DummyHash, "definitely-not-the-dummy-password")
	if err != nil {
		t.Fatalf("DummyHash verify: %v", err)
	}
	if ok {
		t.Fatal("dummy hash should not match arbitrary password")
	}
}

func TestValidationMessage(t *testing.T) {
	t.Parallel()
	if msg := ValidationMessage(ErrTooShort); !strings.Contains(msg, "15") {
		t.Fatalf("unexpected message: %q", msg)
	}
	if msg := ValidationMessage(ErrCommonPassword); !strings.Contains(strings.ToLower(msg), "common") {
		t.Fatalf("unexpected message: %q", msg)
	}
}
