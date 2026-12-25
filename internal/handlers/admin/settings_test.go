package admin

import (
	"encoding/json"
	"testing"
)

func TestSettingIntRejectsFractionalNumbers(t *testing.T) {
	tests := []struct {
		name    string
		value   interface{}
		want    int
		wantErr bool
	}{
		{name: "whole JSON number", value: float64(30), want: 30},
		{name: "fractional JSON number", value: 0.5, wantErr: true},
		{name: "whole json.Number", value: json.Number("365"), want: 365},
		{name: "fractional json.Number", value: json.Number("30.5"), wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := settingInt(test.value)
			if (err != nil) != test.wantErr {
				t.Fatalf("settingInt(%v) error = %v, wantErr %v", test.value, err, test.wantErr)
			}
			if err == nil && got != test.want {
				t.Fatalf("settingInt(%v) = %d, want %d", test.value, got, test.want)
			}
		})
	}
}
