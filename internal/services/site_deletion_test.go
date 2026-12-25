package services

import (
	"errors"
	"fmt"
	"testing"
)

func TestSiteDeletionBlockersHasBlockers(t *testing.T) {
	empty := SiteDeletionBlockers{}
	if empty.HasBlockers() {
		t.Fatal("empty blockers should not block")
	}

	blocked := SiteDeletionBlockers{Assets: 1}
	if !blocked.HasBlockers() {
		t.Fatal("assets should block deletion")
	}

	list := blocked.PositiveList()
	if len(list) != 1 || list[0].Kind != "assets" || list[0].Count != 1 {
		t.Fatalf("expected only assets=1 in ordered list, got %#v", list)
	}

	customConfig := SiteDeletionBlockers{WorkflowDefinitions: 1, TaxonomyTerms: 2}
	list = customConfig.PositiveList()
	if len(list) != 2 || list[0].Kind != "workflow_definitions" || list[1].Kind != "taxonomy_terms" {
		t.Fatalf("expected stable custom-config blocker order, got %#v", list)
	}
}

func TestSiteNotEmptyBlockersUnwrapsError(t *testing.T) {
	err := fmt.Errorf("delete site: %w", &ErrSiteNotEmpty{Blockers: SiteDeletionBlockers{Forms: 2}})
	blockers, ok := SiteNotEmptyBlockers(err)
	if !ok || blockers.Forms != 2 {
		t.Fatalf("expected forms=2, got %#v ok=%v", blockers, ok)
	}
}

func TestSiteNotEmptyRejectsUnrelatedErrors(t *testing.T) {
	for _, err := range []error{nil, errors.New("site is not empty")} {
		if blockers, ok := SiteNotEmptyBlockers(err); ok || blockers.HasBlockers() {
			t.Fatalf("unexpected blockers: %#v", blockers)
		}
	}
}
