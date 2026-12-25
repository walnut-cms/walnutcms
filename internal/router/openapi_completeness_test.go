package router_test

import (
	"bytes"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

func TestOpenAPIContractCompleteness(t *testing.T) {
	t.Parallel()
	doc, err := openapi3.NewLoader().LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatal(err)
	}
	mechanicalID := regexp.MustCompile(`^(get|post|put|patch|delete)Api`)
	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			t.Run(method+" "+path, func(t *testing.T) {
				if operation.Summary == "" || strings.Contains(operation.Summary, "/api/") || mechanicalID.MatchString(operation.OperationID) {
					t.Error("operation needs a readable summary and semantic operationId")
				}
				if operation.Description == "" {
					t.Error("operation needs a description")
				}
				if operation.RequestBody != nil {
					for mediaType, media := range operation.RequestBody.Value.Content {
						assertModeledSchema(t, "request "+mediaType, media.Schema, map[*openapi3.Schema]bool{})
					}
				}
				hasSuccess := false
				for status, response := range operation.Responses.Map() {
					// OAuth authorization endpoints succeed by redirecting the browser.
					hasSuccess = hasSuccess || strings.HasPrefix(status, "2") || status == "302"
					if status == "204" || status == "304" {
						if len(response.Value.Content) != 0 {
							t.Errorf("%s must not declare a body", status)
						}
						continue
					}
					if len(response.Value.Content) == 0 {
						t.Errorf("%s response is missing media types and schemas", status)
					}
					for mediaType, media := range response.Value.Content {
						assertModeledSchema(t, status+" "+mediaType, media.Schema, map[*openapi3.Schema]bool{})
					}
				}
				if !hasSuccess {
					t.Error("operation needs an explicit success status")
				}
			})
		}
	}
}

func isHandlerMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	ident, ok := star.X.(*ast.Ident)
	return ok && ident.Name == "Handler"
}

// Arbitrary JSON is valid at dynamic CMS boundaries, but it must be explained.
// This rejects accidentally reintroducing data: {} or anonymous object stubs.
func assertModeledSchema(t *testing.T, location string, ref *openapi3.SchemaRef, seen map[*openapi3.Schema]bool) {
	t.Helper()
	if ref == nil || ref.Value == nil {
		t.Errorf("%s: missing schema", location)
		return
	}
	schema := ref.Value
	if seen[schema] {
		return
	}
	seen[schema] = true
	composed := len(schema.AllOf)+len(schema.AnyOf)+len(schema.OneOf) > 0
	if schema.Type == nil && !composed && len(schema.Required) == 0 && schema.Description == "" {
		t.Errorf("%s: unmodeled JSON value", location)
	}
	if schema.Type.Includes("object") && len(schema.Properties) == 0 && !composed && schema.AdditionalProperties.Schema == nil && schema.Description == "" {
		t.Errorf("%s: unexplained free-form object", location)
	}
	for name, property := range schema.Properties {
		assertModeledSchema(t, location+"."+name, property, seen)
	}
	if schema.Items != nil {
		assertModeledSchema(t, location+"[]", schema.Items, seen)
	}
	if schema.AdditionalProperties.Schema != nil {
		assertModeledSchema(t, location+".*", schema.AdditionalProperties.Schema, seen)
	}
	for _, refs := range []openapi3.SchemaRefs{schema.AllOf, schema.AnyOf, schema.OneOf} {
		for _, child := range refs {
			assertModeledSchema(t, location, child, seen)
		}
	}
}

func TestOpenAPIHandlerInputs(t *testing.T) {
	t.Parallel()
	doc, err := openapi3.NewLoader().LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(openAPISpecPath(t))
	fset := token.NewFileSet()
	handlers := map[string]*ast.FuncDecl{}
	for _, pkg := range []string{"admin", "public", "plugin", "runner", "oauth"} {
		files, err := filepath.Glob(filepath.Join(root, "internal", "handlers", pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(fset, file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, declaration := range parsed.Decls {
				// Handlers are methods on each package's *Handler, which
				// carries injected dependencies; x-handler names them pkg.Method.
				if fn, ok := declaration.(*ast.FuncDecl); ok && (fn.Recv == nil || isHandlerMethod(fn)) {
					handlers[pkg+"."+fn.Name.Name] = fn
				}
			}
		}
	}
	expression := func(n ast.Node) string {
		var out bytes.Buffer
		if err := format.Node(&out, fset, n); err != nil {
			t.Fatal(err)
		}
		return out.String()
	}
	for path, item := range doc.Paths.Map() {
		for method, operation := range item.Operations() {
			t.Run(method+" "+path, func(t *testing.T) {
				name, _ := operation.Extensions["x-handler"].(string)
				// Protocol handlers built by a constructor decode their own bodies.
				if name == "router.Health" || name == "graphqlapi.NewHandler" || name == "mcpserver.NewHandler" {
					return
				}
				fn := handlers[name]
				if fn == nil {
					t.Fatalf("missing Go handler %q", name)
				}
				queries := map[string]bool{}
				body := false
				// Handlers may read their inputs through package-level helpers
				// shared between routes, so the walk follows those calls too.
				pkg, _, _ := strings.Cut(name, ".")
				visited := map[*ast.FuncDecl]bool{}
				var inspect func(*ast.FuncDecl)
				inspect = func(fn *ast.FuncDecl) {
					if visited[fn] {
						return
					}
					visited[fn] = true
					ast.Inspect(fn.Body, func(n ast.Node) bool {
						call, ok := n.(*ast.CallExpr)
						if !ok {
							return true
						}
						if ident, ok := call.Fun.(*ast.Ident); ok {
							if helper := handlers[pkg+"."+ident.Name]; helper != nil && helper.Recv == nil {
								inspect(helper)
							}
						}
						callee := expression(call.Fun)
						if (callee == "httprequest.DecodeJSON" || callee == "httprequest.DecodeOptionalJSON" || callee == "httprequest.DecodeStrictJSON") || callee == "json.NewDecoder" || callee == "r.ParseMultipartForm" || callee == "r.ParseForm" || callee == "systemupdate.DecodeApplyRequest" {
							body = true
						}
						if callee == "pagination.Parse" {
							queries["limit"], queries["offset"] = true, true
						}
						argument := 0
						if callee != "r.URL.Query().Get" && callee != "q.Get" && callee != "query.Get" {
							return true
						}
						if len(call.Args) > argument {
							if literal, ok := call.Args[argument].(*ast.BasicLit); ok && literal.Kind == token.STRING {
								key, _ := strconv.Unquote(literal.Value)
								queries[key] = true
							}
						}
						return true
					})
				}
				inspect(fn)
				if name == "admin.UpdateEmailPluginConfig" {
					body = true // Dispatches decoding to the plugin-specific helpers.
				}
				if body && operation.RequestBody == nil {
					t.Error("handler reads a body but requestBody is missing")
				}
				if body && name != "admin.TransitionContentEntry" && operation.RequestBody != nil && !operation.RequestBody.Value.Required {
					t.Error("handler rejects an empty body but requestBody is optional")
				}
				if !body && operation.RequestBody != nil {
					t.Error("requestBody declared for a handler that does not read it")
				}
				if name == "public.GetContent" {
					queries["filter"], queries["taxonomy"] = true, true
				}
				for _, parameter := range operation.Parameters {
					if parameter.Value.In != "query" {
						continue
					}
					if !queries[parameter.Value.Name] {
						t.Errorf("query parameter %q is not read by handler", parameter.Value.Name)
					}
					delete(queries, parameter.Value.Name)
				}
				for query := range queries {
					t.Errorf("handler query parameter %q is undocumented", query)
				}
			})
		}
	}
}

func TestOpenAPIRequestContracts(t *testing.T) {
	t.Parallel()
	doc, err := openapi3.NewLoader().LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, path, media string
		valid, invalid      any
	}{
		{"POST", "/api/admin/{site}/assets", "multipart/form-data", map[string]any{"file": "binary"}, map[string]any{"alt_text": "Photo"}},
		{"POST", "/api/admin/plugins/sidecars/install", "multipart/form-data", map[string]any{"package": "zip", "site_id": "site-1"}, map[string]any{"file": "zip"}},
		{"POST", "/api/admin/{site}/assets/folders", "application/json", map[string]any{"name": "Images", "parent_id": nil}, map[string]any{}},
		{"PUT", "/api/admin/{site}/assets/folders/{id}", "application/json", map[string]any{"name": "Images"}, map[string]any{"name": 42}},
		{"PUT", "/api/admin/{site}/assets/{id}/folder", "application/json", map[string]any{"folder_id": nil}, map[string]any{"folder_id": 42}},
		{"PUT", "/api/admin/{site}/assets/{id}", "application/json", map[string]any{"alt_text": "Photo", "caption": "Caption"}, map[string]any{"caption": 42}},
		{"PUT", "/api/admin/{site}/assets/bulk/folder", "application/json", map[string]any{"ids": []any{"819d053f-28d1-4e6c-b201-d45aabac9369"}, "folder_id": nil}, map[string]any{"folder_id": nil}},
		{"DELETE", "/api/admin/{site}/assets/bulk", "application/json", map[string]any{"ids": []any{"819d053f-28d1-4e6c-b201-d45aabac9369"}}, map[string]any{"ids": []any{}}},
		{"PUT", "/api/admin/{site}/forms/{formId}/responses/read", "application/json", map[string]any{"ids": []any{"819d053f-28d1-4e6c-b201-d45aabac9369"}, "read": true}, map[string]any{"all": true, "ids": []any{"819d053f-28d1-4e6c-b201-d45aabac9369"}, "read": true}},
		{"PUT", "/api/admin/{site}/forms/{formId}/responses/read", "application/json", map[string]any{"all": true, "read": true}, map[string]any{"read": true}},
		{"DELETE", "/api/admin/{site}/forms/{formId}/responses/bulk", "application/json", map[string]any{"ids": []any{"819d053f-28d1-4e6c-b201-d45aabac9369"}}, map[string]any{}},
		{"POST", "/api/plugin/v1/{site}/import/assets", "multipart/form-data", map[string]any{"source": "wordpress", "external_id": "42", "file": "binary"}, map[string]any{"file": "binary"}},
		{"POST", "/api/admin/{site}/webhooks/{webhookId}/deliveries/{deliveryId}/replay", "application/json", map[string]any{"reason": "Retry after repair"}, map[string]any{"reason": "no"}},
		{"POST", "/api/v1/{site}/graphql", "application/json", map[string]any{"extensions": map[string]any{"persistedQuery": map[string]any{"version": float64(1), "sha256Hash": strings.Repeat("a", 64)}}}, map[string]any{"extensions": map[string]any{}}},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			operation := doc.Paths.Find(tc.path).GetOperation(tc.method)
			if operation.RequestBody == nil || !operation.RequestBody.Value.Required {
				t.Fatal("request body must be present and required")
			}
			schema := operation.RequestBody.Value.Content[tc.media].Schema.Value
			if err := schema.VisitJSON(tc.valid, openapi3.EnableJSONSchema2020()); err != nil {
				t.Errorf("valid request rejected: %v", err)
			}
			if err := schema.VisitJSON(tc.invalid, openapi3.EnableJSONSchema2020()); err == nil {
				t.Error("invalid request accepted")
			}
		})
	}
	job := doc.Paths.Find("/api/admin/plugins/{id}/jobs").Post.RequestBody.Value.Content["multipart/form-data"].Schema.Value
	if job.Properties["wxr"] == nil || job.Properties["wxr"].Value.Format != "binary" || job.AdditionalProperties.Schema == nil {
		t.Error("plugin jobs must describe file upload and plugin-defined form fields")
	}
	asset := doc.Paths.Find("/api/admin/{site}/assets/{id}").Put.RequestBody.Value.Content["application/json"].Schema.Value
	if _, wrong := asset.Properties["title"]; wrong {
		t.Error("asset metadata uses caption, not title")
	}
	for _, path := range []string{"/api/v1/{site}/content/{typeKey}", "/api/v1/{site}/content/{typeKey}/{slug}", "/api/v1/{site}/graphql"} {
		for _, operation := range doc.Paths.Find(path).Operations() {
			if operation.Security == nil || !slices.ContainsFunc(*operation.Security, func(r openapi3.SecurityRequirement) bool { return len(r) == 0 }) {
				t.Errorf("%s must document anonymous access for public sites", path)
			}
		}
	}
}

// DTO fields are checked separately from runtime payloads so a field added to a
// rarely exercised endpoint cannot silently disappear from generated clients.
func TestOpenAPIDTOFields(t *testing.T) {
	t.Parallel()
	doc, err := openapi3.NewLoader().LoadFromFile(openAPISpecPath(t))
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Dir(openAPISpecPath(t))
	types := map[string]*ast.StructType{}
	for _, directory := range []string{
		"internal/handlers/admin", "internal/handlers/plugin", "internal/models",
		"internal/services", "internal/services/webhooks", "internal/plugins",
		"internal/systemupdate", "internal/imageprocessing", "internal/middleware",
		"internal/handlers/runner", "internal/pluginmanifest", "internal/runnerproto",
	} {
		files, err := filepath.Glob(filepath.Join(root, directory, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, declaration := range parsed.Decls {
				group, ok := declaration.(*ast.GenDecl)
				if !ok || group.Tok != token.TYPE {
					continue
				}
				for _, declaration := range group.Specs {
					typeSpec := declaration.(*ast.TypeSpec)
					if structure, ok := typeSpec.Type.(*ast.StructType); ok {
						types[parsed.Name.Name+"."+typeSpec.Name.Name] = structure
					}
				}
			}
		}
	}
	var fieldsFor func(string) []string
	fieldsFor = func(name string) []string {
		structure := types[name]
		if structure == nil {
			t.Fatalf("missing Go DTO %q", name)
		}
		var names []string
		for _, field := range structure.Fields.List {
			tag := ""
			if field.Tag != nil {
				literal, _ := strconv.Unquote(field.Tag.Value)
				tag = reflect.StructTag(literal).Get("json")
			}
			if tag == "-" {
				continue
			}
			if len(field.Names) == 0 {
				embedded := field.Type
				if ptr, ok := embedded.(*ast.StarExpr); ok {
					embedded = ptr.X
				}
				switch embedded := embedded.(type) {
				case *ast.Ident:
					names = append(names, fieldsFor(strings.Split(name, ".")[0]+"."+embedded.Name)...)
				case *ast.SelectorExpr:
					names = append(names, fieldsFor(embedded.X.(*ast.Ident).Name+"."+embedded.Sel.Name)...)
				}
				continue
			}
			if !field.Names[0].IsExported() {
				continue
			}
			jsonName := strings.Split(tag, ",")[0]
			if jsonName == "" {
				jsonName = field.Names[0].Name
			}
			names = append(names, jsonName)
		}
		return names
	}
	for name, schema := range doc.Components.Schemas {
		typeName, _ := schema.Value.Extensions["x-go-type"].(string)
		if typeName == "" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			for _, field := range fieldsFor(typeName) {
				if schema.Value.Properties[field] == nil {
					t.Errorf("Go DTO %s field %q is missing from schema %s", typeName, field, name)
				}
			}
		})
	}
}
