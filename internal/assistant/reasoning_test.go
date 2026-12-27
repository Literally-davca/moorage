package assistant

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// captureCompat runs one compat turn against a scripted server and returns the
// request bodies it saw plus the streamed thinking/text.
func captureCompat(t *testing.T, cfg Config, handler func(n int, w http.ResponseWriter)) ([]map[string]any, string, string, Turn, error) {
	t.Helper()
	var bodies []map[string]any
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n++
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		handler(n, w)
	}))
	t.Cleanup(srv.Close)
	cfg.BaseURL = srv.URL
	var thinking, deltas strings.Builder
	cfg.OnThinking = func(s string) { thinking.WriteString(s) }
	cfg.OnDelta = func(s string) { deltas.WriteString(s) }
	s, err := NewSession(cfg, "sys", "", []Message{{Role: "user", Text: "hi"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	turn, err := s.Next(context.Background())
	return bodies, thinking.String(), deltas.String(), turn, err
}

func sseLines(w http.ResponseWriter, lines ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, l := range lines {
		fmt.Fprintf(w, "data: %s\n\n", l)
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
}

// OpenRouter shape: reasoning:{effort,exclude:false} goes out, reasoning_details
// deltas come back as live thinking (and are not doubled when reasoning is set too).
func TestOpenRouterReasoning(t *testing.T) {
	bodies, thinking, _, turn, err := captureCompat(t,
		Config{Provider: ProviderCompat, Model: "anthropic/claude-sonnet-5", Effort: EffortHigh},
		func(n int, w http.ResponseWriter) {
			sseLines(w,
				`{"choices":[{"delta":{"reasoning_details":[{"type":"reasoning.text","text":"step one "}]}}]}`,
				`{"choices":[{"delta":{"reasoning":"step two","reasoning_details":[{"type":"reasoning.text","text":"step two"}]}}]}`,
				`{"choices":[{"delta":{"content":"Answer"}}]}`,
			)
		})
	if err != nil || turn.Text != "Answer" {
		t.Fatalf("turn %+v, %v", turn, err)
	}
	if thinking != "step one step two" {
		t.Fatalf("thinking %q (doubled or missing)", thinking)
	}
	r, _ := bodies[0]["reasoning"].(map[string]any)
	if r["effort"] != "high" || r["exclude"] != false {
		t.Fatalf("reasoning param: %v", bodies[0]["reasoning"])
	}
}

// Effort off on a compatible gateway is reasoning:{enabled:false}; on Ollama and
// OpenAI reasoning models it is reasoning_effort:"none". A plain OpenAI model gets
// no parameter at all (it would refuse it on every chat).
func TestReasoningParamShapes(t *testing.T) {
	ok := func(n int, w http.ResponseWriter) { sseLines(w, `{"choices":[{"delta":{"content":"ok"}}]}`) }
	cases := []struct {
		cfg      Config
		key      string
		wantJSON string // "" = parameter must be absent
	}{
		{Config{Provider: ProviderCompat, Model: "m", Effort: EffortOff}, "reasoning", `{"enabled":false}`},
		{Config{Provider: ProviderCompat, Model: "m", Effort: EffortLow}, "reasoning", `{"effort":"low","exclude":false}`},
		{Config{Provider: ProviderOllama, Model: "qwen3", Effort: EffortOff}, "reasoning_effort", `"none"`},
		{Config{Provider: ProviderOllama, Model: "qwen3", Effort: EffortMedium}, "reasoning_effort", `"medium"`},
		{Config{Provider: ProviderOpenAI, Model: "gpt-5", Effort: EffortLow}, "reasoning_effort", `"low"`},
		{Config{Provider: ProviderOpenAI, Model: "o4-mini", Effort: EffortHigh}, "reasoning_effort", `"high"`},
		{Config{Provider: ProviderOpenAI, Model: "gpt-4o", Effort: EffortHigh}, "reasoning_effort", ""},
		{Config{Provider: ProviderOpenAI, Model: "gpt-4o", Effort: EffortHigh}, "reasoning", ""},
	}
	for _, c := range cases {
		bodies, _, _, _, err := captureCompat(t, c.cfg, ok)
		if err != nil {
			t.Fatalf("%+v: %v", c.cfg, err)
		}
		got, present := bodies[0][c.key]
		if c.wantJSON == "" {
			if present {
				t.Errorf("%s/%s: %s must not be sent, got %v", c.cfg.Provider, c.cfg.Model, c.key, got)
			}
			continue
		}
		raw, _ := json.Marshal(got)
		if string(raw) != c.wantJSON {
			t.Errorf("%s/%s effort %s: %s = %s, want %s", c.cfg.Provider, c.cfg.Model, c.cfg.Effort, c.key, raw, c.wantJSON)
		}
	}
}

// A provider that refuses the reasoning parameter (strict gateway, mandatory
// reasoning) is asked again without it; the fallback is named once via OnNote.
func TestReasoningRefusedRetry(t *testing.T) {
	var notes []string
	bodies, thinking, _, turn, err := captureCompat(t,
		Config{Provider: ProviderCompat, Model: "m", Effort: EffortOff, OnNote: func(s string) { notes = append(notes, s) }},
		func(n int, w http.ResponseWriter) {
			if n == 1 {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"reasoning is mandatory for this model and cannot be disabled"}}`)
				return
			}
			sseLines(w,
				`{"choices":[{"delta":{"reasoning_content":"thinking anyway "}}]}`,
				`{"choices":[{"delta":{"content":"done"}}]}`,
			)
		})
	if err != nil || turn.Text != "done" || len(bodies) != 2 {
		t.Fatalf("turn %+v, %v, %d requests", turn, err, len(bodies))
	}
	if _, present := bodies[1]["reasoning"]; present {
		t.Fatal("second request still carries the refused reasoning parameter")
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "refused the thinking") {
		t.Fatalf("notes %v", notes)
	}
	if thinking != "thinking anyway " {
		t.Fatalf("reasoning_content thinking %q", thinking)
	}
}

// Both tolerated refusals in a row: stream_options first, then reasoning.
func TestStreamOptionsAndReasoningRefused(t *testing.T) {
	bodies, _, _, turn, err := captureCompat(t,
		Config{Provider: ProviderCompat, Model: "m", Effort: EffortMedium},
		func(n int, w http.ResponseWriter) {
			switch n {
			case 1:
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"unknown parameter: stream_options"}}`)
			case 2:
				w.WriteHeader(400)
				fmt.Fprint(w, `{"error":{"message":"Unrecognized request argument supplied: reasoning"}}`)
			default:
				sseLines(w, `{"choices":[{"delta":{"content":"ok"}}]}`)
			}
		})
	if err != nil || turn.Text != "ok" || len(bodies) != 3 {
		t.Fatalf("turn %+v, %v, %d requests", turn, err, len(bodies))
	}
	if _, ok := bodies[2]["stream_options"]; ok {
		t.Fatal("stream_options still sent")
	}
	if _, ok := bodies[2]["reasoning"]; ok {
		t.Fatal("reasoning still sent")
	}
}

// Content as an array of parts, in a stream and in a whole (non-streamed) answer
// with reasoning_details on the message.
func TestContentPartsShapes(t *testing.T) {
	_, thinking, deltas, turn, err := captureCompat(t,
		Config{Provider: ProviderCompat, Model: "m", Effort: EffortMedium},
		func(n int, w http.ResponseWriter) {
			sseLines(w, `{"choices":[{"delta":{"content":[{"type":"text","text":"Hel"},{"type":"text","text":"lo"}]}}]}`)
		})
	if err != nil || turn.Text != "Hello" || deltas != "Hello" {
		t.Fatalf("stream parts: turn %+v deltas %q %v", turn, deltas, err)
	}
	_ = thinking

	_, thinking, _, turn, err = captureCompat(t,
		Config{Provider: ProviderCompat, Model: "m", Effort: EffortMedium},
		func(n int, w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"choices":[{"finish_reason":"stop","message":{"content":[{"type":"text","text":"whole"}],"reasoning_details":[{"type":"reasoning.summary","summary":"sum"}]}}],"usage":{"prompt_tokens":3,"completion_tokens":2}}`)
		})
	if err != nil || turn.Text != "whole" || thinking != "sum" || turn.InTokens != 3 {
		t.Fatalf("whole parts: turn %+v thinking %q %v", turn, thinking, err)
	}
}

// An error in the middle of the stream fails the turn (the partial text already
// streamed stays streamed; the chat shows the error after it).
func TestStreamErrorMidway(t *testing.T) {
	_, _, deltas, _, err := captureCompat(t,
		Config{Provider: ProviderCompat, Model: "m", Effort: EffortMedium},
		func(n int, w http.ResponseWriter) {
			sseLines(w,
				`{"choices":[{"delta":{"content":"partial"}}]}`,
				`{"error":{"message":"upstream died","code":502}}`,
			)
		})
	if err == nil || deltas != "partial" {
		t.Fatalf("err %v deltas %q", err, deltas)
	}
}

// Gemini: 2.5 takes a thinkingBudget, 3+ a thinkingLevel, off is budget 0 / minimal.
func TestGeminiThinkingConfigShapes(t *testing.T) {
	cases := []struct {
		model, effort string
		key           string
		want          any
	}{
		{"gemini-2.5-flash", EffortLow, "thinkingBudget", float64(1024)},
		{"gemini-2.5-pro", EffortHigh, "thinkingBudget", float64(24576)},
		{"gemini-2.5-flash", EffortOff, "thinkingBudget", float64(0)},
		{"gemini-3-flash", EffortMedium, "thinkingLevel", "medium"},
		{"gemini-3.1-pro", EffortOff, "thinkingLevel", "minimal"},
	}
	for _, c := range cases {
		var body map[string]any
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]},\"finishReason\":\"STOP\"}]}\n\n")
		}))
		s, err := NewSession(Config{Provider: ProviderGemini, Model: c.model, BaseURL: srv.URL, APIKey: "k",
			Effort: c.effort, OnThinking: func(string) {}}, "s", "", nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Next(context.Background()); err != nil {
			t.Fatalf("%s: %v", c.model, err)
		}
		srv.Close()
		gc, _ := body["generationConfig"].(map[string]any)
		tc, _ := gc["thinkingConfig"].(map[string]any)
		if tc[c.key] != c.want || tc["includeThoughts"] != true {
			t.Errorf("%s effort %s: thinkingConfig %v, want %s=%v + includeThoughts", c.model, c.effort, tc, c.key, c.want)
		}
	}
}

// Anthropic: effort lands in output_config with adaptive thinking; off disables
// thinking; high raises max_tokens (thinking counts against it).
func TestAnthropicEffortParams(t *testing.T) {
	high := newAnthropic(Config{Provider: ProviderAnthropic, Model: "claude-opus-5-5", APIKey: "k", Effort: EffortHigh, OnThinking: func(string) {}}, "s", "", nil, nil)
	if string(high.params.OutputConfig.Effort) != "high" || high.params.Thinking.OfAdaptive == nil || high.params.MaxTokens != 32000 {
		t.Fatalf("high: effort %q adaptive %v maxTokens %d", high.params.OutputConfig.Effort, high.params.Thinking.OfAdaptive, high.params.MaxTokens)
	}
	off := newAnthropic(Config{Provider: ProviderAnthropic, Model: "claude-opus-5-5", APIKey: "k", Effort: EffortOff}, "s", "", nil, nil)
	if off.params.Thinking.OfDisabled == nil || off.params.OutputConfig.Effort != "" {
		t.Fatalf("off: disabled %v effort %q", off.params.Thinking.OfDisabled, off.params.OutputConfig.Effort)
	}
}

// Parallel read tools of one turn run together, keep the model's result order, and
// their foreign flag reaches the action that follows in the same turn. Tool events
// carry the call id and the arguments from the start (live steps in the chat).
func TestRunParallelTools(t *testing.T) {
	var mu sync.Mutex
	var order []string
	read := func(name string, foreign bool) Tool {
		return Tool{Def: ToolDef{Name: name}, Parallel: true, Foreign: foreign, Label: "Reading " + name,
			Run: func(context.Context, json.RawMessage, *State, func(Event)) (string, error) {
				time.Sleep(120 * time.Millisecond)
				mu.Lock()
				order = append(order, name)
				mu.Unlock()
				return name + " result", nil
			}}
	}
	foreignSeen := false
	tools := map[string]Tool{
		"a": read("a", false),
		"b": read("b", true),
		"c": read("c", false),
		"act": {Def: ToolDef{Name: "act"}, Run: func(_ context.Context, _ json.RawMessage, st *State, _ func(Event)) (string, error) {
			foreignSeen = st.ReadForeign
			return "ok", nil
		}},
	}
	s := &scriptSession{turns: []Turn{
		{Calls: []ToolCall{
			{ID: "1", Name: "a", Input: json.RawMessage(`{"x":1}`)},
			{ID: "2", Name: "b", Input: json.RawMessage(`{}`)},
			{ID: "3", Name: "c", Input: json.RawMessage(`{}`)},
			{ID: "4", Name: "act", Input: json.RawMessage(`{}`)},
		}},
		{Text: "done"},
	}}
	var events []Event
	start := time.Now()
	if _, _, err := Run(context.Background(), s, tools, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("3 parallel 120ms reads took %v (serial would be 360ms+)", took)
	}
	if len(s.results) != 1 || len(s.results[0]) != 4 {
		t.Fatalf("results %+v", s.results)
	}
	for i, want := range []string{"a result", "b result", "c result", "ok"} {
		got := s.results[0][i].Content
		if want == "b result" {
			if !strings.Contains(got, "b result") || !strings.Contains(got, "untrusted-data") {
				t.Fatalf("result %d = %q, want wrapped b result", i, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("result %d = %q, want %q (order must stay the model's)", i, got, want)
		}
	}
	if !foreignSeen {
		t.Fatal("the action after a parallel foreign read must see ReadForeign")
	}
	var toolEv *Event
	for i := range events {
		if events[i].Type == "tool" && events[i].CallID == "1" {
			toolEv = &events[i]
		}
	}
	if toolEv == nil || string(toolEv.Args) != `{"x":1}` {
		t.Fatalf("tool event must carry callId and args from the start: %+v", toolEv)
	}
}
