package netguard

import (
	"net"
	"testing"
)

func TestIsPublicIP(t *testing.T) {
	blocked := []string{
		"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1",
		"192.0.0.1", "192.0.2.1", "198.51.100.1", "203.0.113.1", "::1", "fc00::1", "fe80::1",
		"2001:db8::1",
	}
	for _, raw := range blocked {
		if IsPublicIP(net.ParseIP(raw)) {
			t.Errorf("blocked address accepted: %s", raw)
		}
	}
	for _, raw := range []string{"1.1.1.1", "8.8.8.8", "192.0.1.1", "2606:4700:4700::1111"} {
		if !IsPublicIP(net.ParseIP(raw)) {
			t.Errorf("public address rejected: %s", raw)
		}
	}
}

func TestValidateURLImporterPolicy(t *testing.T) {
	policy := DefaultImporterPolicy()
	if err := ValidateURL("https://cdn.example.com/a.jpg", policy); err != nil {
		t.Fatalf("valid https rejected: %v", err)
	}
	if err := ValidateURL("http://cdn.example.com/a.jpg", policy); err != nil {
		t.Fatalf("valid http rejected: %v", err)
	}
	if err := ValidateURL("https://user:pass@cdn.example.com/a.jpg", policy); err == nil {
		t.Fatal("userinfo accepted")
	}
	if err := ValidateURL("https://cdn.example.com:8443/a.jpg", policy); err == nil {
		t.Fatal("non-default https port accepted")
	}
	if err := ValidateURL("ftp://cdn.example.com/a.jpg", policy); err == nil {
		t.Fatal("ftp accepted")
	}
	if err := ValidateURL("http://127.0.0.1/a.jpg", policy); err == nil {
		t.Fatal("loopback accepted")
	}
}
