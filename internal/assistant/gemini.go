package assistant

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ---- Gemini, native API ----------------------------------------------------------------
//
// POST {root}/models/{model}:streamGenerateContent?alt=sse with the key in x-goog-api-key
// (https://ai.google.dev/api/generate-content). The OpenAI-compatible endpoint is still
// used for nothing but the model list fallback: it is a beta layer that rejects some tool
// schemas, merges parallel tool calls and loses the thought signatures of Gemini 3.

// geminiRoot turns a configured address into the native API root: a saved ".../v1beta/openai"
// (the former default) works unchanged.
// geminiRetryDelay is the pause unit before a busy model is asked again (a var for the tests).
var geminiRetryDelay = 2 * time.Second

func geminiRoot(base string) string {
	return strings.TrimSuffix(strings.TrimSuffix(base, "/"), "/openai")
}

type geminiSession struct {
	c        Config
	system   string
	contents []map[string]any
	tools    []map[string]any
	// ids of the calls of the last turn: name by id, and whether Gemini gave the id (it is
	// sent back only then)
	names    map[string]string
	givenIDs map[string]bool
	// noBudget: the model refused the effort level/budget (kept: includeThoughts);
	// noThinking: it refused thinkingConfig altogether. Both are reported once.
	noBudget   bool
	noThinking bool
	noted      bool
}

func newGemini(c Config, system string, history []Message, tools []ToolDef) *geminiSession {
	s := &geminiSession{c: c, system: system}
	for _, m := range history {
		if m.empty() {
			continue
		}
		role := "user"
		if m.Role == "assistant" {
			role = "model"
		}
		parts := []map[string]any{{"text": m.Text}}
		for _, a := range m.Attachments {
			parts = append(parts, map[string]any{"inlineData": map[string]string{"mimeType": a.Type, "data": a.Data}})
		}
		s.contents = append(s.contents, map[string]any{"role": role, "parts": parts})
	}
	var decls []map[string]any
	for _, t := range tools {
		props := t.Schema
		if props == nil {
			props = map[string]any{}
		}
		params := map[string]any{"type": "object", "properties": props}
		if len(t.Required) > 0 {
			params["required"] = t.Required
		}
		d := map[string]any{"name": t.Name, "parametersJsonSchema": params}
		if t.Description != "" {
			d["description"] = t.Description
		}
		decls = append(decls, d)
	}
	if len(decls) > 0 {
		s.tools = []map[string]any{{"functionDeclarations": decls}}
	}
	return s
}

func (s *geminiSession) httpClient() *http.Client {
	if s.c.HTTP != nil {
		return s.c.HTTP
	}
	return &http.Client{Timeout: 5 * time.Minute}
}

// thinkingModel: the models that take thinkingConfig (2.5 and 3+); others answer 400 to it.
func thinkingModel(model string) bool {
	if strings.Contains(model, "2.5") {
		return true
	}
	for _, v := range []string{"gemini-3", "gemini-4", "gemini-5"} {
		if strings.Contains(model, v) {
			return true
		}
	}
	return false
}

// thinkingConfig is the effort in Gemini's shape: Gemini 3+ takes a thinkingLevel,
// 2.5 a thinkingBudget (0 = off on Flash; Pro refuses 0 and the retry drops the
// budget). includeThoughts asks for the readable summary shown live in the chat.
func (s *geminiSession) thinkingConfig() map[string]any {
	if s.noThinking || !thinkingModel(s.c.Model) {
		return nil
	}
	cfg := map[string]any{}
	if s.c.OnThinking != nil {
		cfg["includeThoughts"] = true
	}
	if !s.noBudget {
		effort := NormalizeEffort(s.c.Effort)
		if strings.Contains(s.c.Model, "2.5") {
			cfg["thinkingBudget"] = map[string]int{EffortOff: 0, EffortLow: 1024, EffortMedium: 8192, EffortHigh: 24576}[effort]
		} else if effort == EffortOff {
			cfg["thinkingLevel"] = "minimal" // Gemini 3+ can't switch thinking fully off
		} else {
			cfg["thinkingLevel"] = effort
		}
	}
	if len(cfg) == 0 {
		return nil
	}
	return cfg
}

func (s *geminiSession) endpoint() string {
	model := url.PathEscape(strings.TrimPrefix(s.c.Model, "models/"))
	return geminiRoot(s.c.BaseURL) + "/models/" + model + ":streamGenerateContent?alt=sse"
}

func (s *geminiSession) body() []byte {
	b := map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]any{{"text": s.system}}},
		"contents":          s.contents,
	}
	if len(s.tools) > 0 {
		b["tools"] = s.tools
	}
	if tc := s.thinkingConfig(); tc != nil {
		b["generationConfig"] = map[string]any{"thinkingConfig": tc}
	}
	raw, _ := json.Marshal(b)
	return raw
}

// post sends the request. A busy model (503) and a server error (500) are tried again twice
// before anything was streamed; a 400 about thinking is tried again without it.
func (s *geminiSession) post(ctx context.Context) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint(), bytes.NewReader(s.body()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("x-goog-api-key", s.c.APIKey)
		resp, err := s.httpClient().Do(req)
		if err != nil {
			return nil, unreachableErr(s.c, err)
		}
		if resp.StatusCode < 300 {
			return resp, nil
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		resp.Body.Close()
		low := strings.ToLower(string(raw))
		if resp.StatusCode == http.StatusBadRequest && strings.Contains(low, "thinking") {
			// Ladder: first drop only the effort (a Pro that can't stop thinking, a
			// level the model doesn't offer), then thinkingConfig as a whole.
			if !s.noBudget {
				s.noBudget = true
				s.c.note(&s.noted, "The model refused the thinking level, so it thinks at its own default.")
				continue
			}
			if !s.noThinking {
				s.noThinking = true
				continue
			}
		}
		if (resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusInternalServerError) && attempt < 2 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Duration(attempt+1) * geminiRetryDelay):
			}
			continue
		}
		return nil, s.modelErr(statusErr(resp.StatusCode, raw))
	}
}

func (s *geminiSession) modelErr(err error) error {
	var pe *ProviderError
	if errors.As(err, &pe) && pe.Code == CodeModel {
		pe.Msg = fmt.Sprintf("The provider doesn't know the model %q", s.c.Model)
		if !ChatModel(s.c.Provider, s.c.Model) {
			pe.Msg += " – it isn't a chat model, pick another one in the assistant settings"
		}
		pe.Detail = fmt.Sprintf("%s: %s", strings.SplitN(s.endpoint(), "?", 2)[0], pe.Detail)
	}
	return err
}

type geminiPart struct {
	Text             string `json:"text"`
	Thought          bool   `json:"thought"`
	ThoughtSignature string `json:"thoughtSignature"`
	FunctionCall     *struct {
		ID   string          `json:"id"`
		Name string          `json:"name"`
		Args json.RawMessage `json:"args"`
	} `json:"functionCall"`
}

type geminiChunk struct {
	Candidates []struct {
		Content struct {
			Parts []geminiPart `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	UsageMetadata struct {
		Prompt     int64 `json:"promptTokenCount"`
		Candidates int64 `json:"candidatesTokenCount"`
		Thoughts   int64 `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Message string `json:"message"`
		Status  string `json:"status"`
		Code    int    `json:"code"`
	} `json:"error"`
}

// geminiTurn collects the chunks of one answer.
type geminiTurn struct {
	s        *geminiSession
	t        Turn
	text     strings.Builder
	parts    []map[string]any // the model's parts as they go back into the history
	calls    int
	finish   string
	blocked  string
	gotChunk bool
}

func (g *geminiTurn) add(ch geminiChunk) error {
	if ch.Error != nil {
		raw, _ := json.Marshal(map[string]any{"error": map[string]any{"message": ch.Error.Message}})
		code := ch.Error.Code
		if code == 0 {
			code = http.StatusBadGateway
		}
		return statusErr(code, raw)
	}
	g.gotChunk = true
	if u := ch.UsageMetadata; u.Prompt > 0 || u.Candidates > 0 {
		g.t.InTokens, g.t.OutTokens = u.Prompt, u.Candidates+u.Thoughts
	}
	if ch.PromptFeedback.BlockReason != "" {
		g.blocked = ch.PromptFeedback.BlockReason
	}
	for _, cand := range ch.Candidates {
		if cand.FinishReason != "" {
			g.finish = cand.FinishReason
		}
		for _, p := range cand.Content.Parts {
			switch {
			case p.FunctionCall != nil:
				fc := p.FunctionCall
				args := fc.Args
				if len(bytes.TrimSpace(args)) == 0 || string(args) == "null" {
					args = json.RawMessage("{}")
				}
				id := fc.ID
				if id == "" {
					id = fmt.Sprintf("call_%d", g.calls)
				} else {
					g.s.givenIDs[id] = true
				}
				g.calls++
				g.s.names[id] = fc.Name
				g.t.Calls = append(g.t.Calls, ToolCall{ID: id, Name: fc.Name, Input: args})
				call := map[string]any{"name": fc.Name, "args": args}
				if fc.ID != "" {
					call["id"] = fc.ID
				}
				part := map[string]any{"functionCall": call}
				if p.ThoughtSignature != "" {
					part["thoughtSignature"] = p.ThoughtSignature
				}
				g.parts = append(g.parts, part)
			case p.Thought:
				if p.Text != "" && g.s.c.OnThinking != nil {
					g.s.c.OnThinking(p.Text)
				}
			default:
				if p.Text != "" {
					g.text.WriteString(p.Text)
					if g.s.c.OnDelta != nil {
						g.s.c.OnDelta(p.Text)
						g.t.Streamed = true
					}
				}
				if n := len(g.parts); p.ThoughtSignature == "" && n > 0 && g.parts[n-1]["text"] != nil && g.parts[n-1]["thoughtSignature"] == nil {
					g.parts[n-1]["text"] = g.parts[n-1]["text"].(string) + p.Text // adjacent text, no signature between
				} else if p.Text != "" || p.ThoughtSignature != "" {
					part := map[string]any{"text": p.Text}
					if p.ThoughtSignature != "" {
						part["thoughtSignature"] = p.ThoughtSignature
					}
					g.parts = append(g.parts, part)
				}
			}
		}
	}
	return nil
}

func (s *geminiSession) read(resp *http.Response) (*geminiTurn, error) {
	g := &geminiTurn{s: s}
	defer resp.Body.Close()
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64<<10), 8<<20)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			var ch geminiChunk
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ch) != nil {
				continue
			}
			if err := g.add(ch); err != nil {
				return nil, err
			}
		}
		if err := sc.Err(); err != nil {
			return nil, &ProviderError{Code: CodeUnreachable, Msg: "the connection to the provider broke off", Detail: err.Error()}
		}
		return g, nil
	}
	// not a stream (a proxy that dropped alt=sse): one JSON object, or a list of them
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	var list []geminiChunk
	if json.Unmarshal(raw, &list) != nil {
		var one geminiChunk
		if err := json.Unmarshal(raw, &one); err != nil {
			return nil, &ProviderError{Code: CodeUnreachable, Msg: "the provider sent an answer Moorage can't read"}
		}
		list = []geminiChunk{one}
	}
	for _, ch := range list {
		if err := g.add(ch); err != nil {
			return nil, err
		}
	}
	return g, nil
}

// Next asks for one answer. Gemini now and then answers with nothing (an empty candidate,
// MALFORMED_FUNCTION_CALL); asking again almost always works, so that happens up to twice
// before an error is shown.
func (s *geminiSession) Next(ctx context.Context) (Turn, error) {
	s.names, s.givenIDs = map[string]string{}, map[string]bool{}
	last := ""
	for attempt := 0; attempt < 3; attempt++ {
		resp, err := s.post(ctx)
		if err != nil {
			return Turn{}, err
		}
		g, err := s.read(resp)
		if err != nil {
			return Turn{}, err
		}
		g.t.Text = g.text.String()
		switch g.finish {
		case "MAX_TOKENS":
			g.t.Truncated = true
		case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
			g.t.Refused = true
		}
		if g.blocked != "" {
			g.t.Refused = true
		}
		if g.t.Text == "" && len(g.t.Calls) == 0 && !g.t.Refused && !g.t.Truncated {
			last = g.finish
			s.names, s.givenIDs = map[string]string{}, map[string]bool{}
			continue
		}
		if g.t.Truncated {
			g.t.Calls = nil // never run a tool from a cut-off answer
		}
		if len(g.parts) > 0 {
			s.contents = append(s.contents, map[string]any{"role": "model", "parts": g.parts})
		}
		return g.t, nil
	}
	if last == "" {
		last = "no finish reason"
	}
	return Turn{}, &ProviderError{Code: CodeUnreachable, Msg: "Gemini answered nothing three times in a row – try again or pick another model", Detail: "finishReason: " + last}
}

func (s *geminiSession) AddResults(results []ToolResult) {
	var parts []map[string]any
	for _, r := range results {
		key := "output"
		if r.IsError {
			key = "error"
		}
		fr := map[string]any{"name": s.names[r.ID], "response": map[string]any{key: r.Content}}
		if s.givenIDs[r.ID] {
			fr["id"] = r.ID
		}
		parts = append(parts, map[string]any{"functionResponse": fr})
	}
	if len(parts) > 0 {
		s.contents = append(s.contents, map[string]any{"role": "user", "parts": parts})
	}
}
