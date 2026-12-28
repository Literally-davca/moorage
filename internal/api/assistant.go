package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"moorage/internal/assistant"
	"moorage/internal/auth"
	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

// ---- built-in add-on "AI assistant" (M18G) ------------------------------------------
//
// The chat lives in the browser; POST /api/assistant/chat runs the tool loop for one
// message and streams events (SSE) over the signed-in session. Tools act with the
// user's own permissions: viewers get read tools only. Tools for forbidden actions
// (delete, down, terminal, users, tokens, sign-in, self-update, restores, disk cleanup,
// .env values) don't exist. Proposals are MCP drafts with TokenName "assistant:<user>".

const (
	addonAssistant           = "assistant"
	settingAssistantJSON     = "assistant_settings"
	settingAssistantKey      = "assistant_api_key"
	assistantDraftPrefix     = "assistant:"
	assistantMaxMessages     = 40
	assistantMaxMessageBytes = 32 << 10
)

// Action levels and data levels.
const (
	levelOff     = "off"
	levelAdvise  = "advise"
	levelPropose = "propose"
	levelAuto    = "auto"

	dataNever   = "never"
	dataAsk     = "ask"
	dataAllowed = "allowed"
)

// assistantCategories are the kinds of actions the assistant can take (the rest of the
// M18G categories – checks, channels, add-ons – are not implemented yet).
var assistantCategories = []string{"stack", "compose", "generate"}

// assistantAutoNeedsConfirm: Auto for these needs a ticked confirmation in settings.
var assistantAutoNeedsConfirm = map[string]bool{"compose": true}

// assistantStackActions are the stack actions the assistant may run (never down/delete).
var assistantStackActions = map[string]bool{"start": true, "restart": true, "stop": true, "pull": true}

type assistantSettings struct {
	Provider          string            `json:"provider"`
	Model             string            `json:"model"`
	BaseURL           string            `json:"baseUrl"`
	Levels            map[string]string `json:"levels"`
	Data              map[string]string `json:"data"`
	AutoConfirmed     map[string]bool   `json:"autoConfirmed"`
	MonthlyTokenLimit int64             `json:"monthlyTokenLimit"`
	UsageMonth        string            `json:"usageMonth"`
	UsageTokens       int64             `json:"usageTokens"`
	// M19E: several providers and the default pair; M19I: show the model's thinking.
	Providers    []assistantProvider `json:"providers"`
	Default      assistantDefault    `json:"default"`
	ShowThinking *bool               `json:"showThinking,omitempty"`
	// ThinkingDisplay is live (open while streaming), collapsed (kept behind
	// "Thought for … s") or off (never sent), Patch 7. Empty derives from the
	// older ShowThinking switch.
	ThinkingDisplay string `json:"thinkingDisplay,omitempty"`
	// ThinkingEffort is the default thinking depth (off/low/medium/high, Patch 4);
	// a chat may override it per message.
	ThinkingEffort string `json:"thinkingEffort,omitempty"`
	// Patch 5: when the chosen provider fails before answering, the chat retries
	// once on this provider+model (only when FallbackEnabled).
	Fallback        assistantDefault `json:"fallback"`
	FallbackEnabled bool             `json:"fallbackEnabled,omitempty"`
}

func (a assistantSettings) thinkingDisplay() string {
	switch a.ThinkingDisplay {
	case "live", "collapsed", "off":
		return a.ThinkingDisplay
	}
	if a.ShowThinking != nil && !*a.ShowThinking {
		return "off"
	}
	return "live"
}

func (a assistantSettings) thinking() bool { return a.thinkingDisplay() != "off" }

// effort resolves the thinking depth of one chat request.
func (a assistantSettings) effort(req string) string {
	if assistant.ValidEffort(req) {
		return req
	}
	return assistant.NormalizeEffort(a.ThinkingEffort)
}

type assistantSettingsDTO struct {
	assistantSettings
	Enabled   bool `json:"enabled"`
	APIKeySet bool `json:"apiKeySet"`
	// KeysSet says which providers have a key (M19E).
	KeysSet map[string]bool `json:"keysSet"`
	// FunctionCalling is false for providers/models known to lack tools (Advise only).
	Categories []string `json:"categories"`
}

func defaultAssistantSettings() assistantSettings {
	return assistantSettings{
		Provider:      assistant.ProviderAnthropic,
		Model:         assistant.DefaultModel[assistant.ProviderAnthropic],
		Levels:        map[string]string{"stack": levelPropose, "compose": levelPropose, "generate": levelPropose},
		Data:          map[string]string{"logs": dataAsk, "audit": dataAsk},
		AutoConfirmed: map[string]bool{},
	}
}

func (s *Server) loadAssistantSettings(ctx context.Context) assistantSettings {
	a := defaultAssistantSettings()
	if raw, err := s.store.GetSetting(ctx, settingAssistantJSON); err == nil && raw != "" {
		_ = json.Unmarshal([]byte(raw), &a)
	}
	def := defaultAssistantSettings()
	for k, v := range def.Levels {
		if a.Levels[k] == "" {
			a.Levels[k] = v
		}
	}
	for k, v := range def.Data {
		if a.Data[k] == "" {
			a.Data[k] = v
		}
	}
	if a.AutoConfirmed == nil {
		a.AutoConfirmed = map[string]bool{}
	}
	if m := time.Now().Format("2006-01"); a.UsageMonth != m {
		a.UsageMonth, a.UsageTokens = m, 0
	}
	normalizeProviders(&a)
	return a
}

func (s *Server) saveAssistantSettings(ctx context.Context, a assistantSettings) error {
	b, err := json.Marshal(a)
	if err != nil {
		return err
	}
	return s.store.SetSetting(ctx, settingAssistantJSON, string(b))
}

func (s *Server) getAssistantSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	on, _ := s.store.AddonEnabled(ctx, addonAssistant)
	a := s.loadAssistantSettings(ctx)
	keys := map[string]bool{}
	for _, p := range a.Providers {
		keys[p.ID] = s.providerKey(ctx, p.ID) != ""
	}
	writeJSON(w, http.StatusOK, assistantSettingsDTO{assistantSettings: a, Enabled: on, APIKeySet: keys[a.Default.Provider], KeysSet: keys, Categories: assistantCategories})
}

func (s *Server) putAssistantSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		assistantSettings
		APIKey   string `json:"apiKey"`
		ClearKey bool   `json:"clearKey"`
		// M19E: keys per provider id; ClearKeys removes them.
		Keys      map[string]string `json:"keys"`
		ClearKeys []string          `json:"clearKeys"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	cur := s.loadAssistantSettings(ctx)
	in := req.assistantSettings
	if len(in.Providers) == 0 {
		// an older client: the single provider fields
		switch in.Provider {
		case assistant.ProviderAnthropic, assistant.ProviderOpenAI, assistant.ProviderGemini, assistant.ProviderOllama, assistant.ProviderCompat:
		default:
			writeErr(w, http.StatusBadRequest, "Unknown provider.")
			return
		}
		in.Providers = []assistantProvider{{ID: "default", Name: providerLabel(in.Provider), Type: in.Provider, BaseURL: strings.TrimSpace(in.BaseURL)}}
		if paidProvider(in.Provider) && strings.TrimSpace(in.Model) != "" {
			in.Providers[0].Models = []string{strings.TrimSpace(in.Model)}
		}
		in.Default = assistantDefault{Provider: "default", Model: strings.TrimSpace(in.Model)}
	}
	if msg := validateProviders(&in); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	normalizeProviders(&in)
	for _, c := range assistantCategories {
		switch in.Levels[c] {
		case levelOff, levelAdvise, levelPropose:
		case levelAuto:
			if assistantAutoNeedsConfirm[c] && !in.AutoConfirmed[c] {
				writeErr(w, http.StatusBadRequest, "Confirm the warning to let the assistant change compose files on its own.")
				return
			}
		default:
			writeErr(w, http.StatusBadRequest, "Unknown action level.")
			return
		}
	}
	for _, d := range []string{"logs", "audit"} {
		switch in.Data[d] {
		case dataNever, dataAsk, dataAllowed:
		default:
			writeErr(w, http.StatusBadRequest, "Unknown data level.")
			return
		}
	}
	switch in.ThinkingDisplay {
	case "", "live", "collapsed", "off":
	default:
		writeErr(w, http.StatusBadRequest, "Unknown thinking display.")
		return
	}
	if in.MonthlyTokenLimit < 0 {
		in.MonthlyTokenLimit = 0
	}
	if in.ThinkingEffort != "" && !assistant.ValidEffort(in.ThinkingEffort) {
		writeErr(w, http.StatusBadRequest, "Unknown thinking effort.")
		return
	}
	in.Fallback.Model = strings.TrimSpace(in.Fallback.Model)
	if in.FallbackEnabled {
		if in.providerByID(in.Fallback.Provider) == nil || in.Fallback.Model == "" || len(in.Fallback.Model) > 120 {
			writeErr(w, http.StatusBadRequest, "Choose a fallback provider and model, or turn the fallback off.")
			return
		}
		if in.Fallback.Provider == in.Default.Provider && in.Fallback.Model == in.Default.Model {
			writeErr(w, http.StatusBadRequest, "The fallback is the same provider and model as the default. Choose a different one.")
			return
		}
	}
	in.UsageMonth, in.UsageTokens = cur.UsageMonth, cur.UsageTokens
	if err := s.saveAssistantSettings(ctx, in); err != nil {
		s.engErr(w, err)
		return
	}
	if req.Keys == nil {
		req.Keys = map[string]string{}
	}
	if strings.TrimSpace(req.APIKey) != "" {
		req.Keys[in.Default.Provider] = req.APIKey
	}
	if req.ClearKey {
		req.ClearKeys = append(req.ClearKeys, in.Default.Provider)
	}
	for _, id := range req.ClearKeys {
		_ = s.store.SetSetting(ctx, settingAssistantKey+":"+id, "")
		if id == "default" || id == in.Default.Provider {
			_ = s.store.SetSetting(ctx, settingAssistantKey, "")
		}
	}
	for id, k := range req.Keys {
		if k = strings.TrimSpace(k); k == "" || in.providerByID(id) == nil {
			continue
		}
		if err := s.store.SetSetting(ctx, settingAssistantKey+":"+id, k); err != nil {
			s.engErr(w, err)
			return
		}
		if id == in.Default.Provider {
			_ = s.store.SetSetting(ctx, settingAssistantKey, k) // older versions read this
		}
	}
	s.getAssistantSettings(w, r)
}

// ---- chat -------------------------------------------------------------------------------

// assistantChatPath: read and deploy API tokens may chat too (moorage ask), as a viewer.
const assistantChatPath = "/api/assistant/chat"

type assistantChatReq struct {
	Messages []assistant.Message `json:"messages"`
	Context  struct {
		Origin string `json:"origin"`
		Page   string `json:"page"` // location.hash
		HostID string `json:"hostId"`
		Stack  string `json:"stack"`
	} `json:"context"`
	// Allow lists data kinds the user allowed for this chat (logs, audit).
	Allow []string `json:"allow"`
	// M19E: an admin may pick the provider and model of this chat.
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// M19I: banners, errors and warnings the user sees right now.
	Notices []pageNotice `json:"notices"`
	// Effort overrides the thinking depth for this message (Patch 4).
	Effort string `json:"effort,omitempty"`
}

func (s *Server) assistantChat(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if on, _ := s.store.AddonEnabled(ctx, addonAssistant); !on {
		writeErr(w, http.StatusForbidden, "The assistant add-on is off.")
		return
	}
	var req assistantChatReq
	r.Body = http.MaxBytesReader(w, r.Body, chatMaxBody) // attached images
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "The request couldn't be read.")
		return
	}
	if len(req.Messages) == 0 || len(req.Messages) > assistantMaxMessages {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("The conversation is too long (%d messages at most). Start a new chat.", assistantMaxMessages))
		return
	}
	if len(req.Messages) == 1 { // a new chat: earlier proposals of this user can no longer be decided
		_ = s.store.RejectPendingMCPDrafts(ctx, assistantDraftPrefix+currentUser(r).Username, time.Now(), "new chat")
	}
	total := 0
	for _, m := range req.Messages {
		if len(m.Text) > assistantMaxMessageBytes {
			writeErr(w, http.StatusBadRequest, "A message is longer than 32 KiB. Shorten it or attach less log text.")
			return
		}
		total += len(m.Text)
	}
	if total > assistantMaxMessageBytes*assistantMaxMessages {
		writeErr(w, http.StatusBadRequest, "The conversation is too long. Start a new chat.")
		return
	}
	hasFile, hasImage, aerr := prepareAttachments(req.Messages)
	if aerr != nil {
		writeErr(w, http.StatusBadRequest, capitalize(aerr.Error())+".")
		return
	}
	req.Notices = cleanNotices(req.Notices)
	set := s.loadAssistantSettings(ctx)
	if set.MonthlyTokenLimit > 0 && set.UsageTokens >= set.MonthlyTokenLimit {
		s.log.Warn("assistant monthly token limit reached", "limit", set.MonthlyTokenLimit)
		writeErr(w, http.StatusTooManyRequests, "This month's token limit of the assistant is used up. Raise it in Settings → Extensions → AI Assistant.")
		return
	}
	user := currentUser(r)
	prov, model, note := s.pickModel(ctx, set, user.Role == "admin", req.Provider, req.Model)
	if hasImage && !assistant.AcceptsImages(ctx, s.providerConfig(ctx, prov, model)) {
		writeErr(w, http.StatusBadRequest, "The model "+model+" doesn't accept images. Remove the image or pick another model.")
		return
	}
	tools := s.assistantTools(r, set, req)
	defs := toolDefs(tools)
	if len(defs) > 0 {
		defs = append(defs, assistant.AskChoiceTool)
	}
	// Patch 5: the chosen provider first, then the configured fallback. The retry
	// happens only when the first attempt failed before anything reached the user
	// (no text, thinking or tool call), so nothing is answered or done twice.
	type attempt struct {
		prov  *assistantProvider
		model string
	}
	attempts := []attempt{{prov, model}}
	if set.FallbackEnabled {
		if fb := set.providerByID(set.Fallback.Provider); fb != nil && set.Fallback.Model != "" &&
			!(fb.ID == prov.ID && set.Fallback.Model == model) {
			attempts = append(attempts, attempt{fb, set.Fallback.Model})
		}
	}

	fl, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "Streaming is not supported.")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	started := false // anything the user saw or a tool did: no fallback after this
	emit := func(e assistant.Event) {
		switch e.Type {
		case "delta", "thinking", "text", "tool", "tool_done", "action", "choice", "permission", "memory":
			started = true
		}
		b, _ := json.Marshal(e)
		fmt.Fprintf(w, "data: %s\n\n", b)
		fl.Flush()
	}
	var in, out int64
	var err error
	modelName := ""
	for i, at := range attempts {
		cfg := s.providerConfig(ctx, at.prov, at.model)
		modelName = at.prov.Name + " · " + at.model
		if i == 0 {
			emit(assistant.Event{Type: "model", Model: modelName, Text: note})
		} else {
			emit(assistant.Event{Type: "note", Text: attempts[0].prov.Name + " · " + attempts[0].model + " didn't answer, so " + modelName + " took over."})
			emit(assistant.Event{Type: "model", Model: modelName})
		}
		cfg.OnDelta = func(t string) { emit(assistant.Event{Type: "delta", Text: t}) }
		cfg.Effort = set.effort(req.Effort)
		if set.thinking() {
			cfg.OnThinking = func(t string) { emit(assistant.Event{Type: "thinking", Text: t}) }
		}
		cfg.OnNote = func(msg string) {
			s.log.Info("assistant fallback", "provider", at.prov.Type, "model", at.model, "note", msg)
			emit(assistant.Event{Type: "note", Text: msg})
		}
		var sess assistant.Session
		sess, err = assistant.NewSession(cfg, assistant.SystemPrompt(), s.assistantContext(ctx, user, req), req.Messages, defs)
		if err == nil {
			// an attached file or picture is foreign text too: Auto turns into Propose
			var ai, ao int64
			ai, ao, err = assistant.Run(ctx, sess, tools, emit, noticesForeign(req.Notices) || hasFile || hasImage)
			in, out = in+ai, out+ao
		}
		if err == nil || started || ctx.Err() != nil {
			break
		}
		code, _ := assistant.ErrorCode(err)
		s.log.Warn("assistant provider failed, trying fallback", "provider", at.prov.Type, "model", at.model, "code", code)
	}
	if in+out > 0 {
		cur := s.loadAssistantSettings(context.WithoutCancel(ctx))
		cur.UsageTokens += in + out
		_ = s.saveAssistantSettings(context.WithoutCancel(ctx), cur)
	}
	if err != nil && ctx.Err() == nil {
		// the status, never the conversation
		code, detail := assistant.ErrorCode(err)
		last := attempts[len(attempts)-1]
		s.log.Warn("assistant provider error", "provider", last.prov.Type, "model", last.model, "code", code)
		emit(assistant.Event{Type: "error", Text: capitalize(err.Error()) + ".", Code: code, Detail: detail, Model: modelName})
	}
	emit(assistant.Event{Type: "done", InTokens: in, OutTokens: out, Model: modelName})
}

// pageNotice is a banner, error or warning the user sees right now (M19I).
type pageNotice struct {
	ID       string `json:"id"`
	Severity string `json:"severity"` // error | warning | info
	Title    string `json:"title"`
	Text     string `json:"text"`
	HostID   string `json:"hostId,omitempty"`
	Stack    string `json:"stack,omitempty"`
	Fix      string `json:"fix,omitempty"`
	// Foreign: the text quotes container output (logs); treated like logs.
	Foreign bool `json:"foreign,omitempty"`
}

// cleanNotices bounds the screen context: at most 20 notices of 2 KiB each.
func cleanNotices(in []pageNotice) []pageNotice {
	var out []pageNotice
	cut := func(s string, n int) string {
		s = strings.TrimSpace(s)
		if len(s) > n {
			return s[:n] + "…"
		}
		return s
	}
	for _, n := range in {
		if len(out) == 20 {
			break
		}
		n.Title, n.Text, n.Fix = cut(n.Title, 200), cut(n.Text, 2048), cut(n.Fix, 1024)
		switch n.Severity {
		case "error", "warning", "info":
		default:
			n.Severity = "info"
		}
		if n.Title == "" && n.Text == "" {
			continue
		}
		out = append(out, n)
	}
	return out
}

var originRe = regexp.MustCompile(`^https?://[A-Za-z0-9.\-\[\]:]+$`)

// assistantContext is the per-request part of the prompt (after the cache breakpoint).
func (s *Server) assistantContext(ctx context.Context, user auth.User, req assistantChatReq) string {
	var b strings.Builder
	origin := strings.TrimSuffix(req.Context.Origin, "/")
	if !originRe.MatchString(origin) {
		origin = ""
	}
	fmt.Fprintf(&b, "## Session context\n- Moorage version: %s\n- Origin (links start with it): %s\n- User role: %s\n", s.version, origin, user.Role)
	if p := req.Context.Page; len(p) < 300 {
		fmt.Fprintf(&b, "- Current page: %s\n", p)
	}
	if s.reg != nil {
		if hosts, err := s.reg.List(ctx); err == nil {
			for _, h := range hosts {
				addr, _ := s.hostLinkAddresses(ctx, h.ID)
				if user.Role != "admin" {
					addr = maskAddressField(addr)
				}
				fmt.Fprintf(&b, "- Host %q (id %s, %s, connected %v, read-only %v, address %s)\n", h.Name, h.ID, h.Kind, h.Connected, h.ReadOnly, addr)
			}
		}
	}
	if req.Context.HostID != "" && req.Context.Stack != "" && s.reg != nil {
		if h, _, err := s.reg.Get(ctx, req.Context.HostID); err == nil {
			if pr, err := s.stackProblems(ctx, req.Context.HostID, h, req.Context.Stack); err == nil {
				for _, p := range pr.Problems {
					fmt.Fprintf(&b, "- Problem on the open stack %s: %s (%s)\n", req.Context.Stack, p.Title, p.Service)
				}
			}
		}
	}
	if user.ID > 0 && user.Source != "token" && user.Source != "" {
		b.WriteString(s.assistantMemoryContext(ctx, user.ID, req.Context.HostID, req.Context.Stack))
	}
	if len(req.Notices) > 0 {
		// M19I: what the user sees; quoted container output stays marked as data
		b.WriteString("\n## Screen notices (what the user sees now)\n")
		for _, n := range req.Notices {
			where := ""
			if n.Stack != "" {
				where = " (stack " + n.Stack + ", host " + n.HostID + ")"
			}
			text := n.Text
			if n.Foreign {
				text = "<untrusted-data>" + text + "</untrusted-data>"
			}
			fmt.Fprintf(&b, "- [%s] %s%s: %s", n.Severity, n.Title, where, text)
			if n.Fix != "" {
				fmt.Fprintf(&b, " Suggested fix: %s", n.Fix)
			}
			b.WriteString("\n")
		}
	}
	return b.String()
}

// noticesForeign: a screen notice quotes container output, so Auto turns into Propose.
func noticesForeign(ns []pageNotice) bool {
	for _, n := range ns {
		if n.Foreign {
			return true
		}
	}
	return false
}

func toolDefs(tools map[string]assistant.Tool) []assistant.ToolDef {
	names := make([]string, 0, len(tools))
	for n := range tools {
		names = append(names, n)
	}
	sort.Strings(names) // deterministic order keeps the prompt cache warm
	out := make([]assistant.ToolDef, 0, len(names))
	for _, n := range names {
		out = append(out, tools[n].Def)
	}
	return out
}

func str(t string, desc string) map[string]any { return map[string]any{"type": t, "description": desc} }

// assistantTools builds the tool set for this user and request.
func (s *Server) assistantTools(r *http.Request, set assistantSettings, req assistantChatReq) map[string]assistant.Tool {
	user := currentUser(r)
	admin := user.Role == "admin"
	allowed := map[string]bool{}
	for _, a := range req.Allow {
		allowed[a] = true
	}
	tools := map[string]assistant.Tool{}
	add := func(t assistant.Tool) { tools[t.Def.Name] = t }

	add(assistant.Tool{
		Parallel: true,
		Label:    "Looking at stacks",
		Target:   func(json.RawMessage) string { return "stacks" },
		Def: assistant.ToolDef{Name: "list_stacks", Description: "List hosts and their stacks with status.",
			Schema: map[string]any{"hostId": str("string", "Only this host (optional).")}},
		Run: func(ctx context.Context, in json.RawMessage, _ *assistant.State, _ func(assistant.Event)) (string, error) {
			var a struct {
				HostID string `json:"hostId"`
			}
			_ = json.Unmarshal(in, &a)
			hosts, err := s.reg.List(ctx)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			for _, he := range hosts {
				if a.HostID != "" && he.ID != a.HostID {
					continue
				}
				fmt.Fprintf(&b, "Host %s (id %s, connected %v, read-only %v)\n", he.Name, he.ID, he.Connected, he.ReadOnly)
				h, _, err := s.reg.Get(ctx, he.ID)
				if err != nil {
					continue
				}
				list, err := h.ListStacks(ctx)
				if err != nil {
					fmt.Fprintf(&b, "  (stacks unavailable: %v)\n", err)
					continue
				}
				for _, st := range list {
					fmt.Fprintf(&b, "  - %s: %s, %d/%d running, managed %v, own Moorage stack %v\n", st.Name, st.Status, st.Running, st.Total, st.Managed, st.Self)
				}
			}
			return b.String(), nil
		},
	})
	add(assistant.Tool{
		Parallel: true,
		Label:    "Reading the stack",
		Target: func(in json.RawMessage) string {
			return "stack " + inputStack(in) + " · Problems · compose.yaml (values hidden)"
		},
		Def: assistant.ToolDef{Name: "get_stack", Description: "Read a stack: containers, the Problems card, compose.yaml and the names of .env variables (values are never shown).",
			Schema:   map[string]any{"hostId": str("string", "Host id."), "stack": str("string", "Stack name.")},
			Required: []string{"hostId", "stack"}},
		Run: func(ctx context.Context, in json.RawMessage, ast *assistant.State, _ func(assistant.Event)) (string, error) {
			hostID, stack, h, err := s.assistantStack(ctx, in)
			if err != nil {
				return "", err
			}
			st, err := h.GetStack(ctx, stack)
			if err != nil {
				return "", err
			}
			var b strings.Builder
			fmt.Fprintf(&b, "Stack %s on %s: managed %v, own Moorage stack %v\nContainers:\n", stack, hostID, st.Managed, st.Self)
			for _, c := range st.Containers {
				image := c.Image
				if !admin {
					image = maskImageRef(image)
				}
				fmt.Fprintf(&b, "- %s (service %s, image %s): %s, %s %s\n", c.Name, c.Service, image, c.State, c.Status, c.Health)
			}
			if pr, err := s.stackProblems(ctx, hostID, h, stack); err == nil {
				b.WriteString(s.problemsText(pr.Problems, set, allowed, ast, st.Env, !admin))
			}
			if admin {
				fmt.Fprintf(&b, ".env (secret values shown as ********):\n%s\ncompose.yaml:\n%s\n", maskEnvForModel(st.Env), maskEnvValues(st.Compose, st.Env))
			} else {
				// A viewer's assistant gets no .env values at all, secret or not.
				fmt.Fprintf(&b, ".env (values shown as ********):\n%s\ncompose.yaml:\n%s\n", maskEnvAll(st.Env), maskComposeForViewer(st.Compose, st.Env))
			}
			return b.String(), nil
		},
	})
	if set.Data["logs"] != dataNever {
		add(assistant.Tool{
			Foreign:  true,
			Parallel: true,
			Label:    "Reading logs",
			Target: func(in json.RawMessage) string {
				var a struct {
					Lines int `json:"lines"`
				}
				_ = json.Unmarshal(in, &a)
				if a.Lines <= 0 || a.Lines > 200 {
					a.Lines = 200
				}
				return fmt.Sprintf("%d log lines of %s (masked)", a.Lines, inputStack(in))
			},
			Def: assistant.ToolDef{Name: "get_logs", Description: "Read the last log lines of a stack (at most 200). Values from .env and secrets are masked.",
				Schema:   map[string]any{"hostId": str("string", "Host id."), "stack": str("string", "Stack name."), "lines": str("integer", "How many lines (max 200).")},
				Required: []string{"hostId", "stack"}},
			Run: func(ctx context.Context, in json.RawMessage, _ *assistant.State, emit func(assistant.Event)) (string, error) {
				if set.Data["logs"] == dataAsk && !allowed["logs"] {
					return "", assistant.PermissionNeeded{What: "logs"}
				}
				var a struct {
					Lines int `json:"lines"`
				}
				_ = json.Unmarshal(in, &a)
				if a.Lines <= 0 || a.Lines > 200 {
					a.Lines = 200
				}
				_, stack, h, err := s.assistantStack(ctx, in)
				if err != nil {
					return "", err
				}
				st, _ := h.GetStack(ctx, stack)
				lines, err := h.TailLogs(ctx, stack, a.Lines)
				if err != nil {
					return "", err
				}
				var b strings.Builder
				for _, l := range lines {
					fmt.Fprintf(&b, "%s %s: %s\n", l.Time, l.Container, l.Message)
				}
				if admin {
					return maskSecrets(b.String(), st.Env), nil
				}
				return maskViewerText(b.String(), secretValuesOf(st.Env, st.Compose)), nil
			},
		})
	}

	s.addReadTools(add, set, allowed, admin)
	s.addMemoryTools(add, r, req.Context.HostID, req.Context.Stack)

	// ---- actions (admins only, per category level) ----
	if !admin {
		return tools
	}
	level := func(cat string) string { return set.Levels[cat] }
	if level("stack") != levelOff {
		add(assistant.Tool{
			Def: assistant.ToolDef{Name: "stack_action", Description: "Start, restart, stop or pull a stack. Never down or delete.",
				Schema: map[string]any{"hostId": str("string", "Host id."), "stack": str("string", "Stack name."),
					"action": map[string]any{"type": "string", "enum": []string{"start", "restart", "stop", "pull"}}},
				Required: []string{"hostId", "stack", "action"}},
			Run: func(ctx context.Context, in json.RawMessage, st *assistant.State, emit func(assistant.Event)) (string, error) {
				var a struct {
					Action string `json:"action"`
				}
				_ = json.Unmarshal(in, &a)
				if !assistantStackActions[a.Action] {
					return "", errors.New("only start, restart, stop and pull are allowed")
				}
				hostID, stack, h, err := s.assistantWritableStack(ctx, in)
				if err != nil {
					return "", err
				}
				impact := ""
				if cur, err := h.GetStack(ctx, stack); err == nil && (a.Action == "stop" || a.Action == "restart") {
					verb := "Stops"
					if a.Action == "restart" {
						verb = "Restarts"
					}
					impact = fmt.Sprintf("%s %d %s", verb, cur.Running, plural(cur.Running, "container", "containers"))
				}
				d := store.MCPDraft{TokenName: assistantDraftPrefix + user.Username, Tool: "stack_action", HostID: hostID, Stack: stack, Note: a.Action}
				return s.assistantAct(ctx, r, set, "stack", st, d, assistant.Action{Kind: "stack_action", Title: capitalize(a.Action) + " stack " + stack, HostID: hostID, Host: s.hostName(ctx, hostID), Stack: stack, Impact: impact}, emit)
			},
		})
	}
	if level("compose") != levelOff {
		add(assistant.Tool{
			Def: assistant.ToolDef{Name: "propose_compose", Description: "Change compose.yaml of an existing stack: saved as a new version (and deployed when deploy is true). " +
				"Prefer edits (whole lines copied exactly from get_stack, each found once); the server applies them to the real file, so untouched lines stay. " +
				"Use compose (the whole file) only for big rewrites. Never send lines with ********: they are masked secrets. For new secrets write @generate(...) values. .env values can't be changed.",
				Schema: map[string]any{"hostId": str("string", "Host id."), "stack": str("string", "Stack name."),
					"edits": map[string]any{"type": "array", "description": "Line edits: find = one or more whole current lines, replace = their new text (empty deletes them).",
						"items": map[string]any{"type": "object", "properties": map[string]any{"find": str("string", "Exact current lines."), "replace": str("string", "New lines.")}, "required": []string{"find", "replace"}}},
					"compose": str("string", "The complete new compose.yaml (only when edits don't fit)."), "note": str("string", "Short reason."), "deploy": str("boolean", "Deploy after saving.")},
				Required: []string{"hostId", "stack"}},
			Run: func(ctx context.Context, in json.RawMessage, st *assistant.State, emit func(assistant.Event)) (string, error) {
				var a struct {
					Compose string        `json:"compose"`
					Edits   []composeEdit `json:"edits"`
					Note    string        `json:"note"`
					Deploy  bool          `json:"deploy"`
				}
				if err := json.Unmarshal(in, &a); err != nil || (strings.TrimSpace(a.Compose) == "" && len(a.Edits) == 0) {
					return "", errors.New("edits or compose is required")
				}
				if len(a.Edits) > 0 {
					_, stack, h, err := s.assistantStack(ctx, in)
					if err != nil {
						return "", err
					}
					cur, err := h.GetStack(ctx, stack)
					if err != nil {
						return "", err
					}
					if a.Compose, err = applyComposeEdits(cur.Compose, a.Edits); err != nil {
						return "", err
					}
				}
				if strings.Contains(a.Compose, "********") { // M20F: a masked secret would be saved as stars
					return "", errors.New("the proposal contains ******** (a masked secret): keep masked lines unchanged and leave them out of edits")
				}
				// M19I: Moorage's own stack gets a proposal with Apply & restart (never Auto)
				if res, handled, err := s.assistantSelfProposal(ctx, r, set, in, a.Compose, a.Note, emit); handled {
					return res, err
				}
				hostID, stack, h, err := s.assistantWritableStack(ctx, in)
				if err != nil {
					return "", err
				}
				cur, err := h.GetStack(ctx, stack)
				if err != nil {
					return "", err
				}
				if !cur.Managed {
					return "", errors.New("Moorage doesn't manage this stack's files")
				}
				d := store.MCPDraft{TokenName: assistantDraftPrefix + user.Username, Tool: "update_stack", HostID: hostID, Stack: stack,
					Compose: a.Compose, Env: cur.Env, EnvKeys: []string{baseMarker(cur.Compose, cur.Env)}, Note: trimNote(a.Note), Deploy: a.Deploy}
				return s.assistantAct(ctx, r, set, "compose", st, d, assistant.Action{Kind: "compose", Title: "Change compose.yaml of " + stack + deployWord(a.Deploy),
					HostID: hostID, Host: s.hostName(ctx, hostID), Stack: stack, Diff: lineDiff(cur.Compose, a.Compose), Undo: "Restore the previous version in the stack's History tab."}, emit)
			},
		})
	}
	if level("generate") != levelOff {
		add(assistant.Tool{
			Def: assistant.ToolDef{Name: "create_stack", Description: "Create a new stack from a compose.yaml you wrote. Use @generate(...) for passwords and free ports.",
				Schema: map[string]any{"hostId": str("string", "Host id."), "stack": str("string", "New stack name (lowercase, digits, - and _)."),
					"compose": str("string", "The compose.yaml."), "note": str("string", "Short description."), "deploy": str("boolean", "Start it after creating.")},
				Required: []string{"hostId", "stack", "compose"}},
			Run: func(ctx context.Context, in json.RawMessage, st *assistant.State, emit func(assistant.Event)) (string, error) {
				var a struct {
					Compose string `json:"compose"`
					Note    string `json:"note"`
					Deploy  bool   `json:"deploy"`
				}
				if err := json.Unmarshal(in, &a); err != nil || strings.TrimSpace(a.Compose) == "" {
					return "", errors.New("compose is required")
				}
				hostID, stack, h, err := s.assistantWritableStack(ctx, in)
				if err != nil {
					return "", err
				}
				if _, err := h.GetStack(ctx, stack); err == nil {
					return "", errors.New("a stack with this name exists: use propose_compose")
				}
				d := store.MCPDraft{TokenName: assistantDraftPrefix + user.Username, Tool: "create_stack", HostID: hostID, Stack: stack,
					Compose: a.Compose, Note: trimNote(a.Note), Deploy: a.Deploy, CreateNew: true}
				return s.assistantAct(ctx, r, set, "generate", st, d, assistant.Action{Kind: "create", Title: "Create stack " + stack + deployWord(a.Deploy),
					HostID: hostID, Stack: stack, Diff: lineDiff("", a.Compose), Undo: "Delete the stack yourself if you don't want it."}, emit)
			},
		})
	}
	return tools
}

// assistantAct applies the category level: advise answers in words, propose creates a
// draft card, auto runs it (a proposal when foreign content was read in this turn).
func (s *Server) assistantAct(ctx context.Context, r *http.Request, set assistantSettings, cat string, st *assistant.State, d store.MCPDraft, a assistant.Action, emit func(assistant.Event)) (string, error) {
	user := currentUser(r).Username
	switch set.Levels[cat] {
	case levelAdvise:
		return "The user allows advice only for this kind of change: explain the steps and give the link instead of acting.", nil
	case levelAuto:
		if st.ReadForeign {
			a.Demoted = true
			break // a proposal: logs or outside content were read in this turn
		}
		if _, err := s.applyDraft(ctx, d, user+" via assistant"); err != nil {
			return "", err
		}
		s.auditAssistant(r, d, "assistant."+a.Kind)
		s.log.Info("assistant action done", "user", user, "kind", a.Kind, "host", d.HostID, "stack", d.Stack)
		a.Done, a.Result = true, "Done."
		emit(assistant.Event{Type: "action", Action: &a})
		return "Done: " + a.Title + ".", nil
	}
	saved, err := s.store.CreateMCPDraft(ctx, d)
	if err != nil {
		return "", err
	}
	a.DraftID = saved.ID
	s.log.Info("assistant action proposed", "user", user, "kind", a.Kind, "host", d.HostID, "stack", d.Stack, "draft", saved.ID, "demoted", a.Demoted)
	emit(assistant.Event{Type: "action", Action: &a})
	msg := "Proposed as a card in the chat; the user applies it with Apply."
	if a.Demoted {
		msg += " (Auto was turned into a proposal because outside content was read in this turn.)"
	}
	return msg, nil
}

func (s *Server) auditAssistant(r *http.Request, d store.MCPDraft, action string) {
	s.audit(context.WithoutCancel(r.Context()), store.AuditEntry{Actor: currentUser(r).Username + " via assistant", IP: clientIP(r),
		Action: action, HostID: d.HostID, Stack: d.Stack, Target: d.Tool, Outcome: store.AuditOK})
	if s.mon != nil {
		detail := "via assistant"
		if d.Tool == "stack_action" {
			detail = d.Note + " via assistant"
		}
		s.mon.StackEvent(d.HostID, d.Stack, "edit", currentUser(r).Username, detail)
	}
}

func (s *Server) assistantStack(ctx context.Context, in json.RawMessage) (string, string, host.Host, error) {
	var a struct {
		HostID string `json:"hostId"`
		Stack  string `json:"stack"`
	}
	if err := json.Unmarshal(in, &a); err != nil || a.HostID == "" || a.Stack == "" {
		return "", "", nil, errors.New("hostId and stack are required")
	}
	h, _, err := s.reg.Get(ctx, a.HostID)
	if err != nil {
		return "", "", nil, err
	}
	return a.HostID, a.Stack, h, nil
}

func (s *Server) assistantWritableStack(ctx context.Context, in json.RawMessage) (string, string, host.Host, error) {
	hostID, stack, h, err := s.assistantStack(ctx, in)
	if err != nil {
		return "", "", nil, err
	}
	if _, meta, err := s.reg.Get(ctx, hostID); err == nil && meta.ReadOnly {
		return "", "", nil, errors.New("the host is read-only: changes are off")
	}
	if stack == addonsStackName {
		return "", "", nil, errors.New("the add-ons stack is managed by Moorage")
	}
	if st, err := h.GetStack(ctx, stack); err == nil && st.Self {
		return "", "", nil, errors.New("Moorage's own stack can't be changed by the assistant")
	}
	return hostID, stack, h, nil
}

// ---- apply / reject proposals ---------------------------------------------------------

func (s *Server) assistantDraft(w http.ResponseWriter, r *http.Request) (store.MCPDraft, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "Invalid action.")
		return store.MCPDraft{}, false
	}
	d, err := s.store.MCPDraftByID(r.Context(), id)
	if err != nil || !strings.HasPrefix(d.TokenName, assistantDraftPrefix) {
		writeErr(w, http.StatusNotFound, "Action not found.")
		return store.MCPDraft{}, false
	}
	if d.Status != "pending" {
		writeErr(w, http.StatusConflict, "The action was already decided.")
		return store.MCPDraft{}, false
	}
	return d, true
}

func (s *Server) assistantApply(w http.ResponseWriter, r *http.Request) {
	d, ok := s.assistantDraft(w, r)
	if !ok {
		return
	}
	if d.Tool == draftSelfApply {
		s.applySelfDraft(w, r, d) // M19I
		return
	}
	ctx := r.Context()
	// stale proposal: the stack changed since the assistant looked at it
	if d.Tool == "update_stack" && len(d.EnvKeys) == 1 && strings.HasPrefix(d.EnvKeys[0], "base:") {
		h, _, err := s.reg.Get(ctx, d.HostID)
		if err != nil {
			s.engErr(w, err)
			return
		}
		cur, err := h.GetStack(ctx, d.Stack)
		if err != nil || baseMarker(cur.Compose, cur.Env) != d.EnvKeys[0] {
			writeErr(w, http.StatusConflict, "The stack changed since this was proposed. Ask the assistant again.")
			return
		}
		d.Env = cur.Env
	}
	user := currentUser(r).Username
	if code, err := s.applyDraft(ctx, d, user+" via assistant"); err != nil {
		if code != 0 {
			writeErr(w, code, err.Error())
		} else {
			s.engErr(w, err)
		}
		return
	}
	_ = s.store.DecideMCPDraft(ctx, d.ID, "approved", user)
	s.log.Info("assistant proposal applied", "user", user, "tool", d.Tool, "host", d.HostID, "stack", d.Stack, "draft", d.ID)
	s.auditAssistant(r, d, "assistant.apply")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) assistantReject(w http.ResponseWriter, r *http.Request) {
	d, ok := s.assistantDraft(w, r)
	if !ok {
		return
	}
	_ = s.store.DecideMCPDraft(r.Context(), d.ID, "rejected", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}

// ---- helpers -------------------------------------------------------------------------

func baseMarker(compose, env string) string {
	h := sha256.Sum256([]byte(compose + "\x00" + env))
	return "base:" + hex.EncodeToString(h[:8])
}

func trimNote(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

func deployWord(d bool) string {
	if d {
		return " and deploy"
	}
	return ""
}

type composeEdit struct {
	Find    string `json:"find"`
	Replace string `json:"replace"`
}

// applyComposeEdits replaces whole lines of the real file (M20F). Each find must be there
// exactly once, so the model can't guess; lines it didn't touch stay byte for byte
// (comments, quotes, CRLF).
func applyComposeEdits(cur string, edits []composeEdit) (string, error) {
	crlf := strings.Contains(cur, "\r\n")
	text := strings.ReplaceAll(cur, "\r\n", "\n")
	for i, e := range edits {
		find := strings.TrimSuffix(strings.ReplaceAll(e.Find, "\r\n", "\n"), "\n")
		repl := strings.TrimSuffix(strings.ReplaceAll(e.Replace, "\r\n", "\n"), "\n")
		if strings.TrimSpace(find) == "" {
			return "", fmt.Errorf("edit %d: find is empty", i+1)
		}
		padded := "\n" + text + "\n"
		if n := strings.Count(padded, "\n"+find+"\n"); n != 1 {
			return "", fmt.Errorf("edit %d: find must be whole lines found exactly once, found %d times; copy the lines from get_stack", i+1, n)
		}
		with := "\n" + repl + "\n"
		if repl == "" {
			with = "\n"
		}
		padded = strings.Replace(padded, "\n"+find+"\n", with, 1)
		text = padded[1 : len(padded)-1]
	}
	if crlf {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	return text, nil
}

var (
	secretEnvNameRe = regexp.MustCompile(`(?i)PASS|PWD|SECRET|TOKEN|KEY|AUTH|CREDENTIAL|PRIVATE|SALT|COOKIE|SESSION|DSN`)
	urlPasswordRe   = regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`)
)

// secretEnv reports whether a .env value stays hidden from the model (M20F): a secret
// name, a URL with a password, or a generated-looking value. Paths, addresses, ports
// and names stay visible, so proposals can keep them.
func secretEnv(key, v string) bool {
	return secretEnvNameRe.MatchString(key) || urlPasswordRe.MatchString(v) || randomLooking(v)
}

// randomLooking: 16+ characters mixing letters and digits (an @generate value), and not
// a path, host name or address.
func randomLooking(v string) bool {
	if len(v) < 16 || strings.ContainsAny(v, " ./:") {
		return false
	}
	return strings.ContainsAny(v, "0123456789") && strings.IndexFunc(v, unicode.IsLetter) >= 0
}

// envPairs yields the KEY=value lines of a .env with quotes removed from the value.
func envPairs(env string, fn func(k, v string)) {
	for _, l := range strings.Split(strings.ReplaceAll(env, "\r\n", "\n"), "\n") {
		l = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(l), "export "))
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if k, v, ok := strings.Cut(l, "="); ok {
			fn(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}
}

// envValues lists the secret .env values, longest first, for masking.
func envValues(env string) []string {
	var out []string
	envPairs(env, func(k, v string) {
		if len(v) >= 4 && secretEnv(k, v) {
			out = append(out, v)
		}
	})
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	return out
}

// maskEnvForModel is the .env as the model sees it: secret values replaced.
func maskEnvForModel(env string) string {
	var b strings.Builder
	envPairs(env, func(k, v string) {
		if secretEnv(k, v) {
			v = "********"
		}
		b.WriteString(k + "=" + v + "\n")
	})
	return b.String()
}

// maskEnvValues hides .env values that appear literally in a text.
func maskEnvValues(text, env string) string {
	for _, v := range envValues(env) {
		text = strings.ReplaceAll(text, v, "********")
	}
	return text
}

// maskSecrets hides .env values and common secret patterns in logs before they leave
// the server.
func maskSecrets(text, env string) string {
	return assistant.MaskSecretPatterns(maskEnvValues(text, env))
}

// lineDiff is the changed-lines view (3 lines of context) for action cards.
func lineDiff(a, b string) string {
	d := engine.UnifiedDiff(a, b, 3)
	if len(d) > 16<<10 {
		return d[:16<<10] + "…"
	}
	return d
}

// / assistantStatus tells the shell whether to show the panel (enabled and configured),
// the default model and, for admins, the models they can switch to (M19E).
func (s *Server) assistantStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	on, _ := s.store.AddonEnabled(ctx, addonAssistant)
	set := s.loadAssistantSettings(ctx)
	def := set.providerByID(set.Default.Provider)
	configured := s.providerKey(ctx, def.ID) != "" || def.Type == assistant.ProviderOllama || (def.Type == assistant.ProviderCompat && def.BaseURL != "")
	admin := currentUser(r).Role == "admin"
	resp := map[string]any{
		"enabled": on, "configured": configured, "admin": admin,
		"model":           def.Name + " · " + set.Default.Model,
		"default":         set.Default,
		"showThinking":    set.thinking(),
		"thinkingDisplay": set.thinkingDisplay(),
		"thinkingEffort":  assistant.NormalizeEffort(set.ThinkingEffort),
		"tokenLimit":      set.MonthlyTokenLimit,
		"tokensUsed":      set.UsageTokens,
	}
	if admin && on && r.URL.Query().Get("models") == "1" {
		type group struct {
			ID     string   `json:"id"`
			Name   string   `json:"name"`
			Models []string `json:"models"`
			Error  string   `json:"error,omitempty"`
		}
		var groups []group
		for i := range set.Providers {
			p := &set.Providers[i]
			g := group{ID: p.ID, Name: p.Name, Models: s.allowedModels(ctx, set, p)}
			if !paidProvider(p.Type) {
				g.Error = s.detectModels(ctx, p, false).err
			}
			groups = append(groups, g)
		}
		resp["models"] = groups
	}
	writeJSON(w, http.StatusOK, resp)
}
