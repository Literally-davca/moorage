package assistant

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"net/http/httptest"
	"testing"
)

// M20I: an empty OpenAI-compatible list falls back to Gemini's native model list.
func TestGeminiModelsFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1beta/openai/models":
			w.Write([]byte(`{"data":[]}`))
		case "/v1beta/models":
			if r.Header.Get("x-goog-api-key") != "k" {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":{"message":"API key not valid. Please pass a valid API key."}}`))
				return
			}
			w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent"]},{"name":"models/embedding-001","supportedGenerationMethods":["embedContent"]}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := Config{Provider: ProviderGemini, BaseURL: srv.URL + "/v1beta/openai", APIKey: "k"}
	ms, err := ListModels(context.Background(), c)
	if err != nil || len(ms) != 1 || ms[0].ID != "gemini-2.5-pro" {
		t.Fatalf("ListModels = %v, %v", ms, err)
	}
	c.APIKey = "bad"
	_, err = ListModels(context.Background(), c)
	if code, _ := ErrorCode(err); code != CodeAuth {
		t.Fatalf("bad key: code %q, err %v", code, err)
	}
}

// M21A: models that can't chat (TTS, image, Veo…) are left out of both lists.
func TestGeminiModelsChatOnly(t *testing.T) {
	native := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1beta/openai/models":
			w.Write([]byte(`{"data":[{"id":"models/gemini-2.5-flash"},{"id":"models/gemini-2.5-flash-preview-tts"},{"id":"models/veo-3.0"}]}`))
		case "/v1beta/models":
			if !native {
				w.WriteHeader(500)
				return
			}
			w.Write([]byte(`{"models":[{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent"]},` +
				`{"name":"models/gemini-2.5-flash-preview-tts","supportedGenerationMethods":["generateContent"]},` +
				`{"name":"models/gemini-2.0-flash-preview-image-generation","supportedGenerationMethods":["generateContent"]}]}`))
		}
	}))
	defer srv.Close()
	c := Config{Provider: ProviderGemini, BaseURL: srv.URL + "/v1beta/openai", APIKey: "k"}
	ms, err := ListModels(context.Background(), c)
	if err != nil || len(ms) != 1 || ms[0].ID != "gemini-2.5-pro" {
		t.Fatalf("native: %v, %v", ms, err)
	}
	native = false
	ms, err = ListModels(context.Background(), c)
	if err != nil || len(ms) != 1 || ms[0].ID != "gemini-2.5-flash" {
		t.Fatalf("compatible fallback: %v, %v", ms, err)
	}
	if ChatModel(ProviderOpenAI, "tts-1") != true || ChatModel(ProviderGemini, "imagen-4.0") != false {
		t.Fatal("ChatModel filters only Gemini")
	}
}

// M21A: a 404 names the model and the address.
func TestModelErrNamesModel(t *testing.T) {
	s := &compatSession{c: Config{Provider: ProviderGemini, Model: "gemini-2.5-flash-preview-tts", BaseURL: "https://x/v1beta/openai"}}
	err := s.modelErr(describeStatus(404, "not found"))
	var pe *ProviderError
	if !errors.As(err, &pe) || !strings.Contains(pe.Msg, "gemini-2.5-flash-preview-tts") || !strings.Contains(pe.Msg, "isn't a chat model") ||
		!strings.Contains(pe.Detail, "https://x/v1beta/openai/chat/completions") {
		t.Fatalf("got %+v", pe)
	}
}

// Azure OpenAI preset: the key goes in an api-key header, never as a Bearer token.
func TestCompatAPIKeyHeader(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "k" || r.Header.Get("Authorization") != "" {
			w.WriteHeader(401)
			return
		}
		w.Write([]byte(`{"data":[{"id":"gpt-5"}]}`))
	}))
	defer srv.Close()
	c := Config{Provider: ProviderCompat, BaseURL: srv.URL + "/openai/v1", APIKey: "k", AuthHeader: "api-key"}
	if ms, err := ListModels(context.Background(), c); err != nil || len(ms) != 1 {
		t.Fatalf("api-key header: %v, %v", ms, err)
	}
	c.AuthHeader = ""
	if _, err := ListModels(context.Background(), c); err == nil {
		t.Fatal("Bearer must not satisfy an api-key endpoint")
	}
}
