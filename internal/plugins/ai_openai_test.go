package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOpenAIGenerateSerializesContextAsSupportedInput(t *testing.T) {
	testAllowInsecureBaseURL = true
	defer func() { testAllowInsecureBaseURL = false }()

	var captured map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&captured); err != nil {
			t.Fatalf("decode request body: %v", err)
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"output_text":"{\"suggestions\":[],\"fields\":[],\"taxonomy_term_ids\":[],\"outline\":[],\"draft\":{\"blocks\":[]}}"}`))
	}))
	defer server.Close()

	plugin := NewOpenAIPlugin()
	if err := plugin.Start(context.Background(), GlobalConfig{
		Public: map[string]interface{}{
			"base_url": server.URL,
		},
		Secrets: map[string]string{
			"api_key": "sk-test",
		},
	}); err != nil {
		t.Fatalf("start plugin: %v", err)
	}

	_, err := plugin.Generate(context.Background(), AIRequest{
		Instructions: "Return JSON",
		Input: map[string]interface{}{
			"operation": "metadata",
			"document": map[string]interface{}{
				"title": "Hello World",
			},
		},
		Schema: map[string]interface{}{
			"type": "object",
		},
	})
	if err != nil {
		t.Fatalf("generate: %v", err)
	}

	rawInput, ok := captured["input"].(string)
	if !ok {
		t.Fatalf("expected input to be a string, got %T", captured["input"])
	}

	var decodedInput map[string]interface{}
	if err := json.Unmarshal([]byte(rawInput), &decodedInput); err != nil {
		t.Fatalf("expected input string to contain JSON context: %v", err)
	}
	if decodedInput["operation"] != "metadata" {
		t.Fatalf("expected operation metadata, got %#v", decodedInput["operation"])
	}
}

func TestOpenAIStopDoesNotInterruptInFlightGenerate(t *testing.T) {
	testAllowInsecureBaseURL = true
	defer func() { testAllowInsecureBaseURL = false }()

	received := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer sk-test" {
			t.Errorf("in-flight request lost its credentials: %q", r.Header.Get("Authorization"))
		}
		close(received)
		<-release
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"output_text":"{\"ok\":true}"}`))
	}))
	defer server.Close()

	plugin := NewOpenAIPlugin()
	if err := plugin.Start(context.Background(), GlobalConfig{
		Public:  map[string]interface{}{"base_url": server.URL},
		Secrets: map[string]string{"api_key": "sk-test"},
	}); err != nil {
		t.Fatalf("start plugin: %v", err)
	}

	type outcome struct {
		result map[string]interface{}
		err    error
	}
	done := make(chan outcome, 1)
	go func() {
		result, err := plugin.Generate(context.Background(), AIRequest{
			Instructions: "Return JSON",
			Input:        map[string]interface{}{},
			Schema:       map[string]interface{}{"type": "object"},
		})
		done <- outcome{result, err}
	}()

	<-received
	if err := plugin.Stop(context.Background()); err != nil {
		t.Fatalf("stop plugin: %v", err)
	}
	if _, err := plugin.Generate(context.Background(), AIRequest{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("expected new calls to be unavailable after stop, got %v", err)
	}
	close(release)

	got := <-done
	if got.err != nil {
		t.Fatalf("in-flight generate was interrupted by stop: %v", got.err)
	}
	if got.result["ok"] != true {
		t.Fatalf("unexpected in-flight result: %#v", got.result)
	}
}

func TestOpenAIGenerateMakesRoomForLongAnswersAndRejectsCutOffOnes(t *testing.T) {
	testAllowInsecureBaseURL = true
	defer func() { testAllowInsecureBaseURL = false }()

	var asked float64
	answer := `{"output_text":"{\"ok\":true}"}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]interface{}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		asked, _ = body["max_output_tokens"].(float64)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(answer))
	}))
	defer server.Close()

	plugin := NewOpenAIPlugin()
	if err := plugin.Start(context.Background(), GlobalConfig{
		Public:  map[string]interface{}{"base_url": server.URL, "max_output_tokens": 300},
		Secrets: map[string]string{"api_key": "sk-test"},
	}); err != nil {
		t.Fatalf("start plugin: %v", err)
	}
	request := AIRequest{Instructions: "Return JSON", Schema: map[string]interface{}{"type": "object"}, MinOutputTokens: 9000}
	if _, err := plugin.Generate(context.Background(), request); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if asked != 9000 {
		t.Fatalf("max_output_tokens = %v, want the 9000 the answer needs", asked)
	}
	request.MinOutputTokens = 10 * maxOpenAIOutputTokens
	if _, err := plugin.Generate(context.Background(), request); err != nil {
		t.Fatalf("generate: %v", err)
	}
	if asked != maxOpenAIOutputTokens {
		t.Fatalf("max_output_tokens = %v, want at most %d", asked, maxOpenAIOutputTokens)
	}

	answer = `{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"output_text":"{\"ok\":true}"}`
	if _, err := plugin.Generate(context.Background(), request); err == nil {
		t.Fatal("an answer that was cut off was used")
	}
}
