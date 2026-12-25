package migrationcli

import (
	"reflect"
	"testing"
)

func TestAuthorMappingPreservesSourceSemantics(t *testing.T) {
	raw := " Editor = first@example.test,editor=second@example.test,broken,Other=x=y "
	for _, tc := range []struct {
		name      string
		fold      bool
		want      map[string]string
		canonical string
	}{
		{"wordpress", false, map[string]string{"Editor": "first@example.test", "editor": "second@example.test", "Other": "x=y"}, "Editor=first@example.test,Other=x=y,editor=second@example.test"},
		{"ghost", true, map[string]string{"editor": "second@example.test", "other": "x=y"}, "editor=second@example.test,other=x=y"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseAuthorMap(raw, tc.fold)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %#v want %#v", got, tc.want)
			}
			if canonical := CanonicalAuthorMap(got); canonical != tc.canonical {
				t.Fatalf("canonical map = %q", canonical)
			}
		})
	}
	if CanonicalAuthorMap(ParseAuthorMap("b=two,a=one", false)) != CanonicalAuthorMap(ParseAuthorMap("a=one,b=two", false)) {
		t.Fatal("map order changes canonical input")
	}
}
