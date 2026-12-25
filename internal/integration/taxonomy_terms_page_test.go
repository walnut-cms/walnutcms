package integration

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
	"github.com/walnut-cms/walnutcms/internal/services"
)

func TestTaxonomyTermsAreSearchedAndPaged(t *testing.T) {
	env, fixtures := setupSeed(t)
	content := services.NewContentService(env.DB)

	if _, err := content.CreateOrUpdateTaxonomy("site-1", services.TaxonomyInput{Key: "topics", Name: "Topics", Mode: "flat"}); err != nil {
		t.Fatalf("create taxonomy: %v", err)
	}
	ids := map[string]string{}
	for _, name := range []string{"Cherry", "Apple", "Banana", "Apricot"} {
		term, err := content.CreateTerm("site-1", "topics", termInput(name, nil))
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		ids[name] = term.ID.String()
	}
	other, err := content.CreateTerm("site-1", "categories", termInput("Avocado", nil))
	if err != nil {
		t.Fatalf("create term in another taxonomy: %v", err)
	}

	for _, test := range []struct {
		query   string
		names   []string
		total   int
		hasMore bool
	}{
		{"", []string{"Apple", "Apricot", "Banana", "Cherry"}, 4, false},
		{"?limit=3", []string{"Apple", "Apricot", "Banana"}, 4, true},
		{"?limit=3&offset=3", []string{"Cherry"}, 4, false},
		{"?search=AP", []string{"Apple", "Apricot"}, 2, false},
		{"?search=nothing", []string{}, 0, false},
		{"?ids=" + ids["Cherry"] + "," + ids["Apple"], []string{"Apple", "Cherry"}, 2, false},
		{"?ids=" + other.ID.String() + "," + uuid.NewString(), []string{}, 0, false},
	} {
		t.Run(test.query, func(t *testing.T) {
			recorder := env.Request(t, http.MethodGet, "/api/admin/site-1/taxonomies/topics/terms"+test.query, nil, &fixtures.SuperAdmin)
			if recorder.Code != http.StatusOK {
				t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
			}
			var body struct {
				Data []models.TaxonomyTerm `json:"data"`
				Meta struct {
					Total   int  `json:"total"`
					HasMore bool `json:"hasMore"`
				} `json:"meta"`
			}
			if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
				t.Fatalf("decode: %v", err)
			}
			names := make([]string, 0, len(body.Data))
			for _, term := range body.Data {
				names = append(names, term.Name)
			}
			if body.Data == nil || !slices.Equal(names, test.names) || body.Meta.Total != test.total || body.Meta.HasMore != test.hasMore {
				t.Fatalf("expected %v of %d (more: %t), got %s", test.names, test.total, test.hasMore, recorder.Body.String())
			}
		})
	}

	invalid := env.Request(t, http.MethodGet, "/api/admin/site-1/taxonomies/topics/terms?ids=nope", nil, &fixtures.SuperAdmin)
	if invalid.Code != http.StatusBadRequest {
		t.Fatalf("expected an invalid id to be rejected, got %d", invalid.Code)
	}
}
