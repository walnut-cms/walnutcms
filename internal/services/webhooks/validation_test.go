package webhooks

import (
	"strings"
	"testing"

	appcrypto "github.com/walnut-cms/walnutcms/internal/crypto"
)

func validEndpointInput() EndpointInput {
	value := "secret"
	return EndpointInput{
		Name: "Build", URL: "https://hooks.example.com/events",
		EventTypes: []string{EventContentPublished}, PayloadMode: "full",
		LogRetentionDays: 30,
		Headers:          []HeaderInput{{Name: "X-Token", Value: &value, IsSecret: true}},
	}
}

func TestValidateEndpointInput(t *testing.T) {
	input := validEndpointInput()
	if err := ValidateEndpointInput(&input); err != nil {
		t.Fatalf("valid endpoint rejected: %v", err)
	}
	if input.Headers[0].Name != "x-token" {
		t.Fatalf("header was not canonicalized: %q", input.Headers[0].Name)
	}

	input = validEndpointInput()
	input.EventTypes = []string{"retired.event"}
	if err := ValidateEndpointInput(&input); err == nil {
		t.Fatal("unknown event type accepted")
	}

	input = validEndpointInput()
	input.Headers[0].Name = "Walnut-Signature"
	if err := ValidateEndpointInput(&input); err == nil {
		t.Fatal("reserved header accepted")
	}
}

func TestValidateNestedPayloadInput(t *testing.T) {
	input := validEndpointInput()
	input.PayloadMode = ""
	input.Payload = &PayloadInput{
		Mode: "custom",
		Mappings: []PayloadMapping{{
			TargetPath: "content.title", Kind: "source",
			SourcePath: "/data/document/title",
		}},
	}
	if err := ValidateEndpointInput(&input); err != nil {
		t.Fatalf("nested payload rejected: %v", err)
	}
	if input.PayloadMode != "custom" || len(input.PayloadMappings) != 1 {
		t.Fatal("nested payload was not normalized")
	}
}

func TestMappingValidation(t *testing.T) {
	tests := []struct {
		name     string
		mappings []PayloadMapping
	}{
		{
			name: "parent child collision",
			mappings: []PayloadMapping{
				{TargetPath: "content", Kind: "literal", Literal: "x"},
				{TargetPath: "content.title", Kind: "literal", Literal: "y"},
			},
		},
		{
			name: "too deep",
			mappings: []PayloadMapping{{
				TargetPath: strings.Repeat("a.", 8) + "a",
				Kind:       "literal", Literal: true,
			}},
		},
		{
			name: "source not allowed",
			mappings: []PayloadMapping{{
				TargetPath: "secret", Kind: "source", SourcePath: "/data/storage_key",
			}},
		},
		{
			name: "object literal",
			mappings: []PayloadMapping{{
				TargetPath: "object", Kind: "literal", Literal: map[string]any{"x": 1},
			}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if err := validateMappings([]string{EventContentPublished}, test.mappings); err == nil {
				t.Fatal("invalid mapping accepted")
			}
		})
	}
}

func TestSigningSecretAndEncryptedHeaderSnapshot(t *testing.T) {
	first, err := GenerateSigningSecret()
	if err != nil {
		t.Fatal(err)
	}
	second, err := GenerateSigningSecret()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "whsec_") || first == second {
		t.Fatal("signing secrets must be prefixed and random")
	}

	appcrypto.Init("webhook-test-key")
	ciphertext, err := encodeHeaders(
		map[string]string{"x-secret": "hidden", "x-visible": "status"},
		[]string{"x-secret"},
	)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(ciphertext, "hidden") || !appcrypto.IsEncrypted(ciphertext) {
		t.Fatal("header snapshot was not encrypted at rest")
	}
	values, secrets, err := decodeHeaders(ciphertext)
	if err != nil {
		t.Fatal(err)
	}
	if values["x-secret"] != "hidden" || !secrets["x-secret"] {
		t.Fatal("encrypted header snapshot did not round trip")
	}
}
