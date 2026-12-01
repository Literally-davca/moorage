package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moorage/internal/cli/client"
)

func TestAskStreamsMasksAndCollectsProposals(t *testing.T) {
	var got client.AskRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/hosts":
			_ = json.NewEncoder(w).Encode(map[string]any{"hosts": []client.HostEntry{{ID: "local", Name: "Hub", Connected: true}}})
		case "/api/assistant/chat":
			b, _ := io.ReadAll(r.Body)
			_ = json.Unmarshal(b, &got)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, ev := range []string{
				`{"type":"model","model":"Ollama · llama3.1"}`,
				`{"type":"delta","text":"It "}`,
				`{"type":"delta","text":"crashed."}`,
				`{"type":"text","text":"It crashed.","streamed":true}`,
				`{"type":"action","action":{"draftId":7,"kind":"compose","title":"Raise memory limit","stack":"app","diff":"-  mem_limit: 128m\n+  mem_limit: 512m"}}`,
				`{"type":"done","inTokens":10,"outTokens":5}`,
			} {
				fmt.Fprintf(w, "data: %s\n\n", ev)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var out bytes.Buffer
	root := newRootCmd("test", ServerHooks{})
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader("panic: connect failed password=hunter2\n"))
	root.SetArgs([]string{"--url", srv.URL, "--token", "mrg_tok", "ask", "--json", "why?"})
	if err := root.Execute(); err != nil {
		t.Fatalf("ask: %v", err)
	}
	q := got.Messages[0].Text
	if !strings.Contains(q, "why?") || !strings.Contains(q, "connect failed") || strings.Contains(q, "hunter2") {
		t.Fatalf("question sent: %q", q)
	}
	var res struct {
		Answer    string             `json:"answer"`
		Proposals []client.AskAction `json:"proposals"`
	}
	if err := json.Unmarshal(out.Bytes(), &res); err != nil || res.Answer != "It crashed." || len(res.Proposals) != 1 || res.Proposals[0].DraftID != 7 {
		t.Fatalf("json output %q: %v", out.String(), err)
	}
}

func TestAskExitCodeWhenAssistantOff(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/hosts" {
			_ = json.NewEncoder(w).Encode(map[string]any{"hosts": []client.HostEntry{{ID: "local", Connected: true}}})
			return
		}
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":"The assistant add-on is off."}`))
	}))
	defer srv.Close()
	root := newRootCmd("test", ServerHooks{})
	root.SetOut(io.Discard)
	root.SetErr(io.Discard)
	root.SetIn(strings.NewReader(""))
	root.SetArgs([]string{"--url", srv.URL, "--token", "mrg_tok", "ask", "hi"})
	err := root.Execute()
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("want exit code 2, got %v (%d)", err, ExitCode(err))
	}
}
