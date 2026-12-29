package services

import "testing"

func TestSafeCSVCell(t *testing.T) {
	for cell, want := range map[string]string{
		"":                    "",
		"Ada":                 "Ada",
		"a=b":                 "a=b",
		"=1+1":                "'=1+1",
		"@SUM(A1)":            "'@SUM(A1)",
		"-2+cmd|' /C calc'!A": "'-2+cmd|' /C calc'!A",
		"+A1":                 "'+A1",
		"+eve@example.com":    "'+eve@example.com",
		"- a list item":       "'- a list item",
		"-5":                  "-5",
		"-0.25":               "-0.25",
		"+44 (0)20-7946.0000": "+44 (0)20-7946.0000",
	} {
		if got := safeCSVCell(cell); got != want {
			t.Errorf("safeCSVCell(%q) = %q, want %q", cell, got, want)
		}
	}
}
