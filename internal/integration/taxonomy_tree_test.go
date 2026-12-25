package integration

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func termInput(name string, parent *models.TaxonomyTerm) services.TaxonomyTermInput {
	input := services.TaxonomyTermInput{Name: name, Slug: strings.ToLower(name)}
	if parent != nil {
		parentID := parent.ID.String()
		input.ParentID = &parentID
	}
	return input
}

func TestTermsCannotBeMovedUnderTheirDescendants(t *testing.T) {
	env, fixtures := setupSeed(t)
	content := services.NewContentService(env.DB)

	grandparent, err := content.CreateTerm("site-1", "categories", termInput("Grandparent", nil))
	if err != nil {
		t.Fatalf("create grandparent: %v", err)
	}
	parent, err := content.CreateTerm("site-1", "categories", termInput("Parent", grandparent))
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	child, err := content.CreateTerm("site-1", "categories", termInput("Child", parent))
	if err != nil {
		t.Fatalf("create child: %v", err)
	}

	for _, target := range []*models.TaxonomyTerm{grandparent, child} {
		move := env.Request(t, http.MethodPut, "/api/admin/site-1/taxonomies/categories/terms/"+grandparent.ID.String(), termInput("Grandparent", target), &fixtures.SuperAdmin)
		if move.Code != http.StatusBadRequest || !strings.Contains(move.Body.String(), "moved under one of its descendants") {
			t.Fatalf("expected moving Grandparent under %s to be rejected, got %d: %s", target.Name, move.Code, move.Body.String())
		}
	}

	// Moving a term to a different branch is still allowed.
	if _, err := content.UpdateTerm("site-1", "categories", child.ID.String(), termInput("Child", grandparent)); err != nil {
		t.Fatalf("expected Child to move under Grandparent: %v", err)
	}
}

func TestConcurrentTermMovesCannotFormALoop(t *testing.T) {
	env, _ := setupSeed(t)
	content := services.NewContentService(env.DB)

	first, err := content.CreateTerm("site-1", "categories", termInput("First", nil))
	if err != nil {
		t.Fatalf("create first: %v", err)
	}
	second, err := content.CreateTerm("site-1", "categories", termInput("Second", nil))
	if err != nil {
		t.Fatalf("create second: %v", err)
	}

	moves := []struct {
		term   *models.TaxonomyTerm
		parent *models.TaxonomyTerm
	}{{first, second}, {second, first}}
	errs := make([]error, len(moves))
	var wg sync.WaitGroup
	for index, move := range moves {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[index] = services.NewContentService(env.DB).UpdateTerm("site-1", "categories", move.term.ID.String(), termInput(move.term.Name, move.parent))
		}()
	}
	wg.Wait()

	rejected := 0
	for _, err := range errs {
		if errors.Is(err, services.ErrTermParentCycle) {
			rejected++
		} else if err != nil {
			t.Fatalf("unexpected move error: %v", err)
		}
	}
	if rejected != 1 {
		t.Fatalf("expected exactly one of the two opposing moves to be rejected, got errors %v", errs)
	}
}

func TestImportLeavesTermsUnparentedWhenParentsWouldLoop(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	results, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:1", Name: "Alpha", Slug: "alpha", ParentExternalID: "category:2"},
		{ExternalID: "category:2", Name: "Beta", Slug: "beta", ParentExternalID: "category:1"},
	})
	if err != nil {
		t.Fatalf("UpsertTerms: %v", err)
	}
	if results[0].Error != "" || !strings.Contains(results[1].Error, "would create a loop") {
		t.Fatalf("expected the second parent link to be skipped as a loop, got %+v", results)
	}

	var beta models.TaxonomyTerm
	if err := env.DB.First(&beta, "id = ?", results[1].TermID).Error; err != nil {
		t.Fatalf("load beta: %v", err)
	}
	if beta.ParentID != nil {
		t.Fatalf("expected Beta to stay unparented, got parent %s", beta.ParentID)
	}
}

// A batch is checked against the tree it produces as a whole, so a valid
// batch does not depend on the order of its inputs.
func TestImportAppliesValidParentMovesInAnyOrder(t *testing.T) {
	env, fixtures := setupSeed(t)
	importService := services.NewImportService(env.DB)

	initial, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:a", Name: "Alpha", Slug: "alpha"},
		{ExternalID: "category:b", Name: "Beta", Slug: "beta", ParentExternalID: "category:a"},
		{ExternalID: "category:c", Name: "Gamma", Slug: "gamma"},
	})
	if err != nil {
		t.Fatalf("seed terms: %v", err)
	}
	for _, result := range initial {
		if result.Error != "" {
			t.Fatalf("unexpected seed error: %+v", initial)
		}
	}

	// B starts under A. Moving A under B is valid only together with moving B
	// under C, which comes later in the batch.
	moved, err := importService.UpsertTerms(fixtures.Site.ID, "wordpress", "categories", []services.ImportTermInput{
		{ExternalID: "category:a", Name: "Alpha", Slug: "alpha", ParentExternalID: "category:b"},
		{ExternalID: "category:b", Name: "Beta", Slug: "beta", ParentExternalID: "category:c"},
	})
	if err != nil {
		t.Fatalf("move terms: %v", err)
	}
	for _, result := range moved {
		if result.Error != "" {
			t.Fatalf("expected both moves to apply, got %+v", moved)
		}
	}

	parentOf := func(termID string) string {
		t.Helper()
		var term models.TaxonomyTerm
		if err := env.DB.First(&term, "id = ?", termID).Error; err != nil {
			t.Fatalf("load term %s: %v", termID, err)
		}
		if term.ParentID == nil {
			return ""
		}
		return term.ParentID.String()
	}
	alphaID, betaID, gammaID := initial[0].TermID, initial[1].TermID, initial[2].TermID
	if got := parentOf(alphaID); got != betaID {
		t.Fatalf("expected Alpha under Beta, got parent %q", got)
	}
	if got := parentOf(betaID); got != gammaID {
		t.Fatalf("expected Beta under Gamma, got parent %q", got)
	}
}
