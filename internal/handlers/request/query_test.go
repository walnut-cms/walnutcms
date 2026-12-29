package request

import (
	"net/url"
	"reflect"
	"testing"
)

func TestBracketParams(t *testing.T) {
	query, err := url.ParseQuery("filter[plan]=a&filter[plan]=b&filter[news]=true&filter=x&filter[open=1&other[plan]=c")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{"plan": {"a", "b"}, "news": {"true"}}
	if got := BracketParams(query, "filter"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestParseNames(t *testing.T) {
	if got := ParseNames(" name, ,email,"); !reflect.DeepEqual(got, []string{"name", "email"}) {
		t.Fatalf("got %v", got)
	}
	if got := ParseNames(""); got == nil || len(got) != 0 {
		t.Fatalf("expected an empty list, got %#v", got)
	}
}
