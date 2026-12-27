package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func sse(w http.ResponseWriter, chunks ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, c := range chunks {
		fmt.Fprintf(w, "data: %s\n\n", c)
	}
}

// The native request: right path, key in a header, tools as parametersJsonSchema, and the
// signed parallel calls come back in the next request together with one user turn of results.
func TestGeminiNativeToolRoundTrip(t *testing.T) {
	var first, second map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		if r.URL.Path != "/v1beta/models/gemini-2.5-pro:streamGenerateContent" || r.URL.Query().Get("alt") != "sse" || r.Header.Get("x-goog-api-key") != "k" || r.URL.Query().Get("key") != "" {
			t.Errorf("bad request: %s?%s key=%q", r.URL.Path, r.URL.RawQuery, r.Header.Get("x-goog-api-key"))
		}
		if n == 1 {
			_ = json.NewDecoder(r.Body).Decode(&first)
			sse(w,
				`{"candidates":[{"content":{"parts":[{"text":"Checking ","thought":false},{"text":"hidden thought","thought":true}]}}]}`,
				`{"candidates":[{"content":{"parts":[{"functionCall":{"name":"list_stacks","args":{}},"thoughtSignature":"sig=="},{"functionCall":{"name":"get_stack","args":{"name":"web"}}}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"thoughtsTokenCount":6}}`)
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&second)
		sse(w, `{"candidates":[{"content":{"parts":[{"text":"done"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()
	var deltas []string
	s, err := NewSession(Config{Provider: ProviderGemini, Model: "gemini-2.5-pro", BaseURL: srv.URL + "/v1beta/openai", APIKey: "k", OnDelta: func(d string) { deltas = append(deltas, d) }},
		"sys", "ctx", []Message{{Role: "user", Text: "hi"}}, []ToolDef{{Name: "list_stacks"}, {Name: "get_stack", Schema: map[string]any{"name": map[string]any{"type": "string"}}, Required: []string{"name"}}})
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.Next(context.Background())
	if err != nil || len(turn.Calls) != 2 || turn.Text != "Checking " || turn.InTokens != 10 || turn.OutTokens != 10 || strings.Join(deltas, "") != "Checking " {
		t.Fatalf("turn %+v, %v, deltas %v", turn, err, deltas)
	}
	if turn.Calls[1].Name != "get_stack" || string(turn.Calls[1].Input) != `{"name":"web"}` {
		t.Fatalf("calls %+v", turn.Calls)
	}
	raw, _ := json.Marshal(first)
	for _, want := range []string{`"systemInstruction"`, `"parametersJsonSchema"`, `"required":["name"]`, `"role":"user"`} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("first request misses %s: %s", want, raw)
		}
	}
	s.AddResults([]ToolResult{{ID: turn.Calls[0].ID, Content: "[]"}, {ID: turn.Calls[1].ID, Content: "boom", IsError: true}})
	if _, err := s.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(second["contents"])
	got := string(raw)
	if !strings.Contains(got, `"thoughtSignature":"sig=="`) || strings.Count(got, `"functionResponse"`) != 2 ||
		!strings.Contains(got, `"name":"list_stacks","response":{"output":"[]"}`) || !strings.Contains(got, `"name":"get_stack","response":{"error":"boom"}`) {
		t.Fatalf("second request contents: %s", got)
	}
	if strings.Contains(got, "hidden thought") || strings.Contains(got, `"id"`) {
		t.Fatalf("thoughts and made-up ids must not go back: %s", got)
	}
}

// An empty answer and a busy model are asked again; a bad key is a clear auth error.
func TestGeminiRetriesAndErrors(t *testing.T) {
	old := geminiRetryDelay
	geminiRetryDelay = time.Millisecond
	defer func() { geminiRetryDelay = old }()
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		switch n {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			w.Write([]byte(`{"error":{"code":503,"message":"The model is overloaded."}}`))
		case 2:
			sse(w, `{"candidates":[{"finishReason":"MALFORMED_FUNCTION_CALL"}]}`)
		default:
			sse(w, `{"candidates":[{"content":{"parts":[{"text":"OK"}]},"finishReason":"STOP"}]}`)
		}
	}))
	defer srv.Close()
	s, _ := NewSession(Config{Provider: ProviderGemini, Model: "m", BaseURL: srv.URL + "/v1beta", APIKey: "k"}, "s", "", []Message{{Role: "user", Text: "hi"}}, nil)
	turn, err := s.Next(context.Background())
	if err != nil || turn.Text != "OK" || n != 3 {
		t.Fatalf("turn %+v, %v after %d requests", turn, err, n)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(400)
		w.Write([]byte(`{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT"}}`))
	}))
	defer bad.Close()
	s, _ = NewSession(Config{Provider: ProviderGemini, Model: "m", BaseURL: bad.URL + "/v1beta", APIKey: "x"}, "s", "", nil, nil)
	if _, err := s.Next(context.Background()); err == nil {
		t.Fatal("want an error")
	} else if code, _ := ErrorCode(err); code != CodeAuth {
		t.Fatalf("code %q, err %v", code, err)
	}
	if _, err := NewSession(Config{Provider: ProviderGemini, Model: "m"}, "s", "", nil, nil); err == nil {
		t.Fatal("a Gemini session needs a key")
	}

	empty := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sse(w, `{"candidates":[{"finishReason":"OTHER"}]}`)
	}))
	defer empty.Close()
	s, _ = NewSession(Config{Provider: ProviderGemini, Model: "m", BaseURL: empty.URL, APIKey: "k"}, "s", "", nil, nil)
	if _, err := s.Next(context.Background()); err == nil || !strings.Contains(err.Error(), "nothing") {
		t.Fatalf("three empty answers: %v", err)
	}
}

// A model that takes no thinkingConfig is asked again without it.
func TestGeminiThinkingFallback(t *testing.T) {
	n := 0
	var withThinking []bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		_, has := b["generationConfig"]
		withThinking = append(withThinking, has)
		if has {
			w.WriteHeader(400)
			w.Write([]byte(`{"error":{"message":"Thinking is not supported for this model"}}`))
			return
		}
		sse(w, `{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}]}`)
	}))
	defer srv.Close()
	s, _ := NewSession(Config{Provider: ProviderGemini, Model: "gemini-2.5-flash", BaseURL: srv.URL, APIKey: "k", Effort: EffortMedium, OnThinking: func(string) {}}, "s", "", nil, nil)
	turn, err := s.Next(context.Background())
	// Patch 4 ladder: budget+thoughts, then thoughts only, then no thinkingConfig.
	if err != nil || turn.Text != "hi" || len(withThinking) != 3 || !withThinking[0] || !withThinking[1] || withThinking[2] {
		t.Fatalf("turn %+v, %v, requests with thinking: %v", turn, err, withThinking)
	}
}
