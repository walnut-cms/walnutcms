package services

import (
	"testing"

	"github.com/google/uuid"

	"github.com/walnut-cms/walnutcms/internal/models"
)

func TestClonePublicDocumentIsolatesNestedDocuments(t *testing.T) {
	original := models.JSONMap{"blocks": []any{map[string]any{"title": "original"}}, "ids": []string{"one"}}
	copied := clonePublicDocument(original)
	copied["blocks"].([]any)[0].(map[string]any)["title"] = "changed"
	copied["ids"].([]string)[0] = "two"
	if original["blocks"].([]any)[0].(map[string]any)["title"] != "original" || original["ids"].([]string)[0] != "one" {
		t.Fatal("clone aliases original document")
	}
}
func TestReferenceResolutionPreservesOrderAndMissingIDs(t *testing.T) {
	id := uuid.NewString()
	refs := map[string]models.JSONMap{id: {"id": id, "slug": "published"}}
	result, err := resolveReferenceFieldFromEntries(models.ContentField{Multiple: true}, []any{id, "missing", id}, refs)
	if err != nil {
		t.Fatal(err)
	}
	values := result.([]any)
	if len(values) != 3 || values[1] != "missing" || values[0].(models.JSONMap)["id"] != id || values[2].(models.JSONMap)["id"] != id {
		t.Fatalf("incorrect refs: %#v", values)
	}
}
func TestPublicIDsCollectedFromNestedBlocks(t *testing.T) {
	id := uuid.NewString()
	fields := []models.ContentField{{Key: "blocks", Type: "block_list", Blocks: []models.ContentBlock{{Key: "card", Fields: []models.ContentField{{Key: "related", Type: "reference", Multiple: true}}}}}}
	document := map[string]any{"blocks": []any{map[string]any{"_blockType": "card", "related": []any{id, id, "invalid"}}}}
	ids := collectPublicFieldIDs("reference", fields, document)
	if len(ids) != 1 {
		t.Fatalf("unique references = %d", len(ids))
	}
}
func BenchmarkCloneContentDocument(b *testing.B) {
	paragraphs := make([]any, 1000)
	for i := range paragraphs {
		paragraphs[i] = map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": "Content paragraph"}}}
	}
	document := models.JSONMap{"content": map[string]any{"type": "doc", "content": paragraphs}}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		clonePublicDocument(document)
	}
}

func TestPublicDocumentCopiesOnlyForExpansion(t *testing.T) {
	for _, include := range [][]string{nil, {"taxonomies"}, {" media "}, {"references"}} {
		document := models.JSONMap{"title": "original"}
		fields := publicDocumentForIncludes(document, include)
		fields["title"] = "changed"
		copies := len(include) > 0 && include[0] != "taxonomies"
		if (document["title"] == "original") != copies {
			t.Fatalf("copy policy for %v", include)
		}
	}
}
func BenchmarkPublicDocumentWithoutExpansion(b *testing.B) {
	document := models.JSONMap{"content": make([]any, 1000)}
	b.ReportAllocs()
	for range b.N {
		_ = publicDocumentForIncludes(document, nil)
	}
}
