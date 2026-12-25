package graphqlapi

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/apperror"
)

func TestResolverErrorKeepsClientErrors(t *testing.T) {
	clientErr := apperror.Invalid("invalid field filter")
	if got := resolverError(context.Background(), clientErr); got != clientErr {
		t.Fatalf("client error replaced: %v", got)
	}
	if resolverError(context.Background(), nil) != nil {
		t.Fatal("nil error replaced")
	}
}

func TestResolverErrorHidesInternalDetails(t *testing.T) {
	got := resolverError(context.Background(), errors.New("pq: relation \"content_entries\" does not exist"))
	if !errors.Is(got, errInternal) {
		t.Fatalf("internal error not replaced: %v", got)
	}
	if strings.Contains(got.Error(), "content_entries") {
		t.Fatal("internal error detail leaked")
	}
}
