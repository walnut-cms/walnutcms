package passwords

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 2
	argonMemory  = 19 * 1024 // KiB = 19 MiB
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16

	// Verify accepts any cost within these bounds, so hashes written before a
	// cost change keep working. The bounds stop a corrupt row from asking for
	// more memory or time than a login may take.
	minArgonMemory  = 8 * 1024
	maxArgonMemory  = 256 * 1024
	maxArgonTime    = 10
	maxArgonThreads = 8
	minArgonBytes   = 16
	maxArgonBytes   = 64

	minCodePoints = 15
	maxCodePoints = 1024
	maxUTF8Bytes  = 4096

	// DummyHash is a fixed Argon2id hash used on nonexistent-user login paths
	// so verification cost stays comparable regardless of account existence.
	DummyHash = "$argon2id$v=19$m=19456,t=2,p=1$SkGy7U5OAP+ppGalsPz/uw$d4Z5Ix06K8R0E8l5FvddhTcZKiko4lCxUg5hoI96SWs"
)

var (
	ErrTooShort       = errors.New("password must be at least 15 characters")
	ErrTooLong        = errors.New("password is too long")
	ErrInvalidUTF8    = errors.New("password must be valid UTF-8")
	ErrCommonPassword = errors.New("password is too common")
	ErrMalformedHash  = errors.New("malformed password hash")
	ErrUnsupported    = errors.New("unsupported password hash")
)

// Validate enforces the shared password policy for all password-setting flows.
func Validate(password string) error {
	if !utf8.ValidString(password) {
		return ErrInvalidUTF8
	}
	if len(password) > maxUTF8Bytes {
		return ErrTooLong
	}
	points := utf8.RuneCountInString(password)
	if points < minCodePoints {
		return ErrTooShort
	}
	if points > maxCodePoints {
		return ErrTooLong
	}
	if IsCommon(password) {
		return ErrCommonPassword
	}
	return nil
}

// Hash returns a PHC-formatted Argon2id hash of password.
func Hash(password string) (string, error) {
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("generate salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		enc.EncodeToString(salt),
		enc.EncodeToString(key),
	), nil
}

// Verify checks a password against an Argon2id hash. It uses the cost stored in
// the hash, which may differ from the cost Hash uses today.
func Verify(encodedHash, password string) (bool, error) {
	encodedHash = strings.TrimSpace(encodedHash)
	if encodedHash == "" {
		return false, ErrMalformedHash
	}
	if !strings.HasPrefix(encodedHash, "$argon2id$") {
		return false, ErrUnsupported
	}
	return verifyArgon2id(encodedHash, password)
}

func verifyArgon2id(encodedHash, password string) (bool, error) {
	params, salt, expected, err := parseArgon2id(encodedHash)
	if err != nil {
		return false, err
	}
	derived := argon2.IDKey([]byte(password), salt, params.time, params.memory, params.threads, uint32(len(expected)))
	if subtle.ConstantTimeCompare(derived, expected) != 1 {
		return false, nil
	}
	return true, nil
}

type argonParams struct {
	memory  uint32
	time    uint32
	threads uint8
}

func parseArgon2id(encoded string) (argonParams, []byte, []byte, error) {
	// $argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 {
		return argonParams{}, nil, nil, ErrMalformedHash
	}
	if parts[1] != "argon2id" {
		return argonParams{}, nil, nil, ErrUnsupported
	}
	if !strings.HasPrefix(parts[2], "v=") {
		return argonParams{}, nil, nil, ErrMalformedHash
	}
	version, err := strconv.Atoi(strings.TrimPrefix(parts[2], "v="))
	if err != nil || version != argon2.Version {
		return argonParams{}, nil, nil, ErrUnsupported
	}

	var memory, time uint64
	var parallelism int
	for _, token := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(token, "=", 2)
		if len(kv) != 2 {
			return argonParams{}, nil, nil, ErrMalformedHash
		}
		switch kv[0] {
		case "m":
			memory, err = strconv.ParseUint(kv[1], 10, 32)
		case "t":
			time, err = strconv.ParseUint(kv[1], 10, 32)
		case "p":
			parallelism, err = strconv.Atoi(kv[1])
		default:
			return argonParams{}, nil, nil, ErrMalformedHash
		}
		if err != nil {
			return argonParams{}, nil, nil, ErrMalformedHash
		}
	}

	if memory < minArgonMemory || memory > maxArgonMemory ||
		time < 1 || time > maxArgonTime ||
		parallelism < 1 || parallelism > maxArgonThreads {
		return argonParams{}, nil, nil, ErrUnsupported
	}

	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil || len(salt) < minArgonBytes || len(salt) > maxArgonBytes {
		return argonParams{}, nil, nil, ErrMalformedHash
	}
	hash, err := enc.DecodeString(parts[5])
	if err != nil || len(hash) < minArgonBytes || len(hash) > maxArgonBytes {
		return argonParams{}, nil, nil, ErrMalformedHash
	}

	return argonParams{
		memory:  uint32(memory),
		time:    uint32(time),
		threads: uint8(parallelism),
	}, salt, hash, nil
}

// ValidationMessage returns a safe field-level reason for weak_password errors.
func ValidationMessage(err error) string {
	switch {
	case errors.Is(err, ErrTooShort):
		return "Password must be at least 15 characters"
	case errors.Is(err, ErrTooLong):
		return "Password is too long"
	case errors.Is(err, ErrInvalidUTF8):
		return "Password must be valid UTF-8"
	case errors.Is(err, ErrCommonPassword):
		return "Password is too common; choose a longer passphrase"
	default:
		return "Password does not meet requirements"
	}
}
