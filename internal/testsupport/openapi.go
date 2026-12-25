package testsupport

import (
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
)

var contract struct {
	sync.Once
	doc    *openapi3.T
	router routers.Router
	err    error
}

// OpenAPIContract shares the parsed contract across integration assertions.
func OpenAPIContract(tb testing.TB) *openapi3.T {
	tb.Helper()
	contract.Do(func() {
		_, file, _, _ := runtime.Caller(0)
		contract.doc, contract.err = openapi3.NewLoader().LoadFromFile(filepath.Join(filepath.Dir(file), "..", "..", "openapi.yaml"))
		if contract.err != nil {
			return
		}
		// Test requests use relative URLs. Server URLs describe deployments, not
		// the path and method matching needed by an in-process handler test.
		local := *contract.doc
		local.Servers = nil
		contract.router, contract.err = legacy.NewRouter(&local)
	})
	if contract.err != nil {
		tb.Fatalf("load OpenAPI contract: %v", contract.err)
	}
	return contract.doc
}

// AssertOpenAPIResponse checks the operation selected by the actual request,
// including status, media type, envelope, and payload. Request validation is
// deliberately separate: negative handler tests send invalid request bodies.
func AssertOpenAPIResponse(tb testing.TB, req *http.Request, rr *httptest.ResponseRecorder) {
	tb.Helper()
	OpenAPIContract(tb)
	if err := validateOpenAPIResponse(req, rr); err != nil {
		tb.Error(err)
	}
}

func validateOpenAPIResponse(req *http.Request, rr *httptest.ResponseRecorder) error {
	route, _, err := contract.router.FindRoute(req)
	if err != nil {
		// Unknown routes/methods are exercised by router and authorization tests.
		return nil
	}
	response := route.Operation.Responses.Value(strconv.Itoa(rr.Code))
	if response == nil && rr.Code >= 200 && rr.Code < 300 {
		return fmt.Errorf("%s %s: undocumented success status %d", req.Method, route.Path, rr.Code)
	}
	if response == nil {
		response = route.Operation.Responses.Default()
	}
	if response == nil || response.Value == nil {
		return fmt.Errorf("%s %s: no response contract for status %d", req.Method, route.Path, rr.Code)
	}
	if len(response.Value.Content) == 0 {
		if rr.Body.Len() != 0 {
			return fmt.Errorf("%s %s: status %d must have no response body", req.Method, route.Path, rr.Code)
		}
		return nil
	}
	mediaType, _, err := mime.ParseMediaType(rr.Result().Header.Get("Content-Type"))
	if err != nil {
		return fmt.Errorf("%s %s: invalid response content type: %w", req.Method, route.Path, err)
	}
	media := response.Value.Content[mediaType]
	if media == nil || media.Schema == nil || media.Schema.Value == nil {
		return fmt.Errorf("%s %s: status %d has undocumented media type %q", req.Method, route.Path, rr.Code, mediaType)
	}
	if mediaType == "application/octet-stream" {
		return nil
	}
	var value any = rr.Body.String()
	if mediaType == "application/json" || mediaType == "application/graphql-response+json" {
		if err := json.Unmarshal(rr.Body.Bytes(), &value); err != nil {
			return fmt.Errorf("%s %s: invalid JSON response: %w", req.Method, route.Path, err)
		}
	}
	if err := media.Schema.Value.VisitJSON(value, openapi3.EnableJSONSchema2020()); err != nil {
		return fmt.Errorf("%s %s: status %d violates its OpenAPI response schema: %w", req.Method, route.Path, rr.Code, err)
	}
	return nil
}
