package valueconv

import (
	"reflect"
	"testing"
)

func TestStorableTextDropsNULAndInvalidUTF8(t *testing.T) {
	t.Parallel()
	if got := StorableText("ok\x00done\xff"); got != "okdone�" {
		t.Fatalf("StorableText() = %q", got)
	}
	if got := StorableText("plain é"); got != "plain é" {
		t.Fatalf("clean text changed: %q", got)
	}
}

func TestStorableJSONCleansNestedStringsAndKeys(t *testing.T) {
	t.Parallel()
	got := StorableJSON(map[string]any{
		"phase\x00": "posts\x00",
		"items":     []any{"a\x00", 3.0, map[string]any{"k": "\xff"}},
		"done":      true,
	})
	want := map[string]any{
		"phase": "posts",
		"items": []any{"a", 3.0, map[string]any{"k": "�"}},
		"done":  true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("StorableJSON() = %#v", got)
	}
}
