package systemupdate

import (
	"strings"
	"testing"
)

func TestDecodeApplyRequest(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{name: "valid", body: `{"expected_version":" v1.2.3 "}`, want: "v1.2.3"},
		{name: "missing", body: `{}`, wantErr: true},
		{name: "unknown prerelease", body: `{"expected_version":"v1.2.3-nightly"}`, wantErr: true},
		{name: "unknown field", body: `{"expected_version":"v1.2.3","force":true}`, wantErr: true},
		{name: "multiple values", body: `{"expected_version":"v1.2.3"}{}`, wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request, err := DecodeApplyRequest(strings.NewReader(test.body))
			if test.wantErr {
				if err == nil {
					t.Fatalf("DecodeApplyRequest() = %+v, want error", request)
				}
				return
			}
			if err != nil || request.ExpectedVersion != test.want {
				t.Fatalf("DecodeApplyRequest() = %+v, %v, want %q", request, err, test.want)
			}
		})
	}
}
