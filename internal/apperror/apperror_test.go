package apperror

import (
	"errors"
	"fmt"
	"testing"
)

func TestInvalidfKeepsMessageAndWrappedCause(t *testing.T) {
	sentinel := errors.New("sentinel")
	err := Invalidf("field %s is wrong: %w", "title", sentinel)

	if err.Error() != "field title is wrong: sentinel" {
		t.Fatalf("message = %q", err.Error())
	}
	if !errors.Is(err, sentinel) {
		t.Fatal("wrapped sentinel is not reachable through errors.Is")
	}
	if !IsInvalid(err) {
		t.Fatal("Invalidf error is not classified as invalid")
	}
}

func TestAsFindsClientErrorThroughWrapping(t *testing.T) {
	wrapped := fmt.Errorf("context: %w", Forbidden("not allowed"))

	appErr, ok := As(wrapped)
	if !ok || appErr.Kind() != KindForbidden || appErr.Error() != "not allowed" {
		t.Fatalf("As() = %v, %v", appErr, ok)
	}
	if IsInvalid(wrapped) {
		t.Fatal("forbidden error classified as invalid")
	}
}

func TestPlainErrorsAreNotClientErrors(t *testing.T) {
	if _, ok := As(errors.New("pq: connection refused")); ok {
		t.Fatal("plain error classified as client-facing")
	}
	if _, ok := As(nil); ok {
		t.Fatal("nil classified as client-facing")
	}
}
