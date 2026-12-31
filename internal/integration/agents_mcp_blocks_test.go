package integration

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/agentauth"
	"github.com/walnut-cms/walnutcms/internal/services"
	"github.com/walnut-cms/walnutcms/internal/testsupport"
)

// Rich text inside a block list is exchanged as Markdown and stored as an
// editor document, exactly like a top-level field. A raw string would look
// empty in the editor, so a reviewer could publish text they never saw.
func TestAgentWritesRichTextInsideBlockLists(t *testing.T) {
	env, fixtures := setupSeed(t)
	testsupport.SetSetting(t, services.SettingAgentAccessEnabled, true)
	site := fixtures.Site.ID
	createType := env.Request(t, http.MethodPost, "/api/admin/"+site+"/content-types", map[string]any{
		"key": "landing", "name": "Landing", "title_field": "title", "slug_field": "title",
		"schema": map[string]any{"fields": []any{
			map[string]any{"key": "title", "label": "Title", "type": "text", "required": true},
			map[string]any{"key": "sections", "label": "Sections", "type": "block_list", "blocks": []any{
				map[string]any{"key": "quote", "label": "Quote", "fields": []any{
					map[string]any{"key": "text", "label": "Text", "type": "rich_text", "required": true},
				}},
			}},
		}},
	}, &fixtures.SuperAdmin)
	if createType.Code != http.StatusCreated {
		t.Fatalf("create content type: %d %s", createType.Code, createType.Body.String())
	}
	tokens := connectAgent(t, env, &fixtures.Editor, []string{site}, []string{agentauth.ScopeContentRead, agentauth.ScopeContentWrite})

	type entry struct {
		ID             string `json:"id"`
		DraftVersionID string `json:"draft_version_id"`
		Fields         struct {
			Sections []map[string]any `json:"sections"`
		} `json:"fields"`
	}
	call := func(tool string, arguments map[string]any) entry {
		t.Helper()
		arguments["site"], arguments["type"] = site, "landing"
		result := callTool(t, env, tokens.AccessToken, tool, arguments)
		if result.IsError {
			t.Fatalf("%s: %s", tool, result.text())
		}
		var output entry
		if err := json.Unmarshal(result.StructuredContent, &output); err != nil {
			t.Fatal(err)
		}
		return output
	}
	stored := func(id string) []any {
		t.Helper()
		rr := env.Request(t, http.MethodGet, "/api/admin/"+site+"/content/landing/"+id, nil, &fixtures.Editor)
		if rr.Code != http.StatusOK {
			t.Fatalf("load entry: %d %s", rr.Code, rr.Body.String())
		}
		var detail struct {
			DraftVersion struct {
				Document struct {
					Sections []any `json:"sections"`
				} `json:"document"`
			} `json:"draft_version"`
		}
		testsupport.DecodeJSON(t, rr, &detail)
		return detail.DraftVersion.Document.Sections
	}

	created := call("create_draft", map[string]any{"fields": map[string]any{
		"title": "Blocks",
		"sections": []any{
			map[string]any{"id": "one", "_blockType": "quote", "text": "First **bold**"},
			map[string]any{"id": "two", "_blockType": "quote", "text": "Second"},
		},
	}})
	before := stored(created.ID)
	for _, item := range before {
		text, ok := item.(map[string]any)["text"].(map[string]any)
		if !ok || text["type"] != "doc" {
			t.Fatalf("stored nested rich text = %#v, want an editor document", item)
		}
	}

	read := call("get_entry", map[string]any{"entry_id": created.ID})
	if len(read.Fields.Sections) != 2 || read.Fields.Sections[0]["text"] != "First **bold**" {
		t.Fatalf("sections read back = %#v", read.Fields.Sections)
	}
	read.Fields.Sections[1]["text"] = "Second, edited"
	updated := call("update_draft", map[string]any{
		"entry_id": created.ID, "base_version_id": read.DraftVersionID,
		"fields": map[string]any{"sections": read.Fields.Sections},
	})
	if updated.Fields.Sections[1]["text"] != "Second, edited" {
		t.Errorf("updated sections = %#v", updated.Fields.Sections)
	}
	after := stored(created.ID)
	if !reflect.DeepEqual(after[0], before[0]) {
		t.Errorf("untouched block = %#v, want %#v", after[0], before[0])
	}
	if encoded, _ := json.Marshal(after[1]); !strings.Contains(string(encoded), `"text":"Second, edited"`) {
		t.Errorf("edited block = %s", encoded)
	}

	comparison := callTool(t, env, tokens.AccessToken, "compare_versions", map[string]any{
		"site": site, "type": "landing", "entry_id": created.ID,
		"base_version_id": created.DraftVersionID, "target_version_id": updated.DraftVersionID,
	})
	var compared struct {
		Base   entry `json:"base"`
		Target entry `json:"target"`
	}
	if comparison.IsError || json.Unmarshal(comparison.StructuredContent, &compared) != nil {
		t.Fatalf("compare_versions: %s", comparison.text())
	}
	if compared.Base.Fields.Sections[1]["text"] != "Second" || compared.Target.Fields.Sections[1]["text"] != "Second, edited" {
		t.Errorf("compared versions = %#v", compared)
	}

	// Blocks an app creates without ids never get one, so formatting an editor
	// adds must survive the app removing the block before it.
	plain := call("create_draft", map[string]any{"fields": map[string]any{
		"title":    "Blocks without ids",
		"sections": []any{map[string]any{"_blockType": "quote", "text": "Remove me"}, map[string]any{"_blockType": "quote", "text": "Keep me"}},
	}})
	formatted := stored(plain.ID)
	formatted[1].(map[string]any)["text"].(map[string]any)["content"].([]any)[0].(map[string]any)["attrs"] = map[string]any{"textAlign": "center"}
	saved := env.Request(t, http.MethodPut, "/api/admin/"+site+"/content/landing/"+plain.ID, map[string]any{
		"base_version_id": plain.DraftVersionID,
		"document":        map[string]any{"title": "Blocks without ids", "sections": formatted},
	}, &fixtures.Editor)
	if saved.Code != http.StatusOK {
		t.Fatalf("format a block: %d %s", saved.Code, saved.Body.String())
	}
	read = call("get_entry", map[string]any{"entry_id": plain.ID})
	call("update_draft", map[string]any{
		"entry_id": plain.ID, "base_version_id": read.DraftVersionID,
		"fields": map[string]any{"sections": read.Fields.Sections[1:]},
	})
	if left := stored(plain.ID); len(left) != 1 || !reflect.DeepEqual(left[0], formatted[1]) {
		t.Errorf("block after the removed one = %#v, want %#v", left, formatted[1])
	}
}
