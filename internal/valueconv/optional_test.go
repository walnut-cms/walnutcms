package valueconv

import (
	"encoding/json"
	"testing"
)

func TestOptional(t *testing.T) {
	type payload struct {
		Name Optional[string] `json:"name,omitzero"`
	}
	for _, test := range []struct {
		body  string
		set   bool
		value *string
	}{
		{`{}`, false, nil},
		{`{"name":null}`, true, nil},
		{`{"name":"Ada"}`, true, new("Ada")},
	} {
		var got payload
		if err := json.Unmarshal([]byte(test.body), &got); err != nil {
			t.Fatalf("%s: %v", test.body, err)
		}
		if got.Name.Set != test.set || (got.Name.Value == nil) != (test.value == nil) ||
			(test.value != nil && *got.Name.Value != *test.value) {
			t.Fatalf("%s: got %+v", test.body, got.Name)
		}
		encoded, err := json.Marshal(got)
		if err != nil || string(encoded) != test.body {
			t.Fatalf("%s: encoded as %s (%v)", test.body, encoded, err)
		}
	}
	var got payload
	if err := json.Unmarshal([]byte(`{"name":3}`), &got); err == nil {
		t.Fatal("a value of the wrong type was accepted")
	}
}
