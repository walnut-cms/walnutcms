package integration

import (
	"encoding/json"
	"testing"

	"github.com/walnut-cms/walnutcms/internal/testsupport"
	"github.com/getkin/kin-openapi/openapi3"
)

func assertOpenAPIResponseSchema(t *testing.T, schemaName string, payload []byte) {
	t.Helper()
	doc := testsupport.OpenAPIContract(t)
	ref := doc.Components.Schemas[schemaName]
	if ref == nil || ref.Value == nil {
		t.Fatalf("OpenAPI schema %s is missing", schemaName)
	}
	var value any
	if err := json.Unmarshal(payload, &value); err != nil {
		t.Fatalf("decode live %s response: %v", schemaName, err)
	}
	if err := ref.Value.VisitJSON(value, openapi3.EnableJSONSchema2020()); err != nil {
		t.Fatalf("live response violates %s: %v\npayload: %s", schemaName, err, payload)
	}
}
