package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moorage/internal/assistant"
	"moorage/internal/auth"
	"moorage/internal/store"
)

// Patch 5: memory CRUD in the API, secret refusal, the remember/forget tools in
// every mode, permission enforcement in the tool set (not only the UI), provider
// CRUD with keys that never come back, and the fallback validation.

func patch5Server(t *testing.T) (*Server, int64, int64) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	ids := map[string]int64{}
	for _, name := range []string{"ann", "ben"} {
		if err := st.UpsertPendingUser(ctx, store.User{Username: name, PasswordHash: "x", Role: "admin", TOTPSecret: "JBSWY3DPEHPK3PXP"}); err != nil {
			t.Fatal(err)
		}
		u, err := st.UserByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = u.ID
	}
	s := &Server{store: st, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return s, ids["ann"], ids["ben"]
}

func userReq(method, path, body string, u auth.User) *http.Request {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	return r.WithContext(context.WithValue(r.Context(), ctxKey{}, u))
}

func annUser(id int64) auth.User {
	return auth.User{ID: id, Username: "ann", Role: "admin", Source: "local"}
}

func TestCleanMemoryTextShapes(t *testing.T) {
	ok := []string{
		"Prefers short answers in Czech",
		"Immich on ep-pi is the family photo backup",
		"Backups run to /mnt/backup-2026 every night",
		"The stack beszel-2026 watches davca-lenovo",
		"Never restart the router stack during the day",
	}
	for _, text := range ok {
		if got, msg := cleanMemoryText(text); msg != "" || got != text {
			t.Errorf("cleanMemoryText(%q) = %q, %q; want it kept", text, got, msg)
		}
	}
	if got, msg := cleanMemoryText("  two\n lines\t here "); msg != "" || got != "two lines here" {
		t.Errorf("whitespace collapse = %q, %q", got, msg)
	}
	bad := []string{
		"",
		"   ",
		strings.Repeat("x", assistantMemoryMaxRunes+1),
		"the db password=hunter22x",
		"heslo: tajne123",
		"api key = abcdef123456",
		"openrouter key sk-or-v1-0123456789abcdef0123456789abcdef",
		"Authorization: Bearer abc.def-ghi",
		"postgres://app:pw1234@db/app is the database",
		"token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.signature",
		"-----BEGIN PRIVATE KEY-----",
		"generated value aB3dE5gH7jK9mN1pQ3sT5vW7yZ9bC2dE",
	}
	for _, text := range bad {
		if _, msg := cleanMemoryText(text); msg == "" {
			t.Errorf("cleanMemoryText(%q) accepted, want refusal", text)
		}
	}
}

func TestAssistantMemoryHandlers(t *testing.T) {
	s, ann, ben := patch5Server(t)
	call := func(h http.HandlerFunc, method, path, body string, u auth.User) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h(w, userReq(method, path, body, u))
		return w
	}
	// create + list
	w := call(s.createAssistantMemory, "POST", "/api/assistant/memory", `{"text":"Prefers Czech answers"}`, annUser(ann))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Memory store.AssistantMemory `json:"memory"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.Memory.ID == 0 {
		t.Fatalf("create body: %s %v", w.Body, err)
	}
	id := created.Memory.ID
	w = call(s.listAssistantMemory, "GET", "/api/assistant/memory", "", annUser(ann))
	if !strings.Contains(w.Body.String(), "Prefers Czech answers") || !strings.Contains(w.Body.String(), `"mode":"ask"`) {
		t.Fatalf("list: %s", w.Body)
	}
	// another user sees nothing and can't touch it
	benUser := auth.User{ID: ben, Username: "ben", Role: "viewer", Source: "local"}
	w = call(s.listAssistantMemory, "GET", "/api/assistant/memory", "", benUser)
	if strings.Contains(w.Body.String(), "Prefers Czech") {
		t.Fatalf("ben sees ann's memory: %s", w.Body)
	}
	put := userReq("PUT", "/api/assistant/memory/x", `{"text":"hijacked"}`, benUser)
	put.SetPathValue("id", itoa64(id))
	w = httptest.NewRecorder()
	s.updateAssistantMemory(w, put)
	if w.Code != http.StatusNotFound {
		t.Fatalf("ben edits ann's memory: %d %s", w.Code, w.Body)
	}
	// secret refused and not stored
	w = call(s.createAssistantMemory, "POST", "/api/assistant/memory", `{"text":"password=hunter22x"}`, annUser(ann))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("secret create: %d %s", w.Code, w.Body)
	}
	if ms, _ := s.store.AssistantMemories(context.Background(), ann); len(ms) != 1 {
		t.Fatalf("secret was stored: %+v", ms)
	}
	// tokens, CLI and demo have no memory (a token id is not a user id)
	for _, u := range []auth.User{
		{ID: ann, Username: "token:x", Role: "admin", Source: "token"},
		{ID: 0, Username: "cli:local", Role: "admin", Source: "local"},
		{ID: 0, Username: "demo", Role: "admin", Source: "local"},
	} {
		if w := call(s.listAssistantMemory, "GET", "/api/assistant/memory", "", u); w.Code != http.StatusForbidden {
			t.Errorf("memory for %+v: %d, want 403", u, w.Code)
		}
	}
	// mode round trip + unknown mode
	w = call(s.putAssistantMemoryMode, "PUT", "/api/assistant/memory/mode", `{"mode":"auto"}`, annUser(ann))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mode":"auto"`) {
		t.Fatalf("mode: %d %s", w.Code, w.Body)
	}
	if w := call(s.putAssistantMemoryMode, "PUT", "/api/assistant/memory/mode", `{"mode":"always"}`, annUser(ann)); w.Code != http.StatusBadRequest {
		t.Fatalf("unknown mode: %d", w.Code)
	}
	// edit, delete, clear
	upd := userReq("PUT", "/api/assistant/memory/x", `{"text":"Prefers short Czech answers"}`, annUser(ann))
	upd.SetPathValue("id", itoa64(id))
	w = httptest.NewRecorder()
	s.updateAssistantMemory(w, upd)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "short Czech") {
		t.Fatalf("update: %d %s", w.Code, w.Body)
	}
	del := userReq("DELETE", "/api/assistant/memory/x", "", annUser(ann))
	del.SetPathValue("id", itoa64(id))
	w = httptest.NewRecorder()
	s.deleteAssistantMemory(w, del)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	call(s.createAssistantMemory, "POST", "/api/assistant/memory", `{"text":"one"}`, annUser(ann))
	call(s.createAssistantMemory, "POST", "/api/assistant/memory", `{"text":"two"}`, annUser(ann))
	w = call(s.clearAssistantMemory, "DELETE", "/api/assistant/memory", "", annUser(ann))
	if !strings.Contains(w.Body.String(), `"deleted":2`) {
		t.Fatalf("clear: %s", w.Body)
	}
}

func itoa64(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func TestRememberForgetToolsModes(t *testing.T) {
	s, ann, _ := patch5Server(t)
	ctx := context.Background()
	toolsFor := func() map[string]assistant.Tool {
		set := defaultAssistantSettings()
		return s.assistantTools(userReq("POST", "/api/assistant/chat", "", annUser(ann)), set, assistantChatReq{})
	}
	remember := func(tools map[string]assistant.Tool, text string, foreign bool) (string, []assistant.Event, error) {
		var events []assistant.Event
		res, err := tools["remember"].Run(ctx, json.RawMessage(`{"text":`+quoteJSON(text)+`}`),
			&assistant.State{ReadForeign: foreign}, func(e assistant.Event) { events = append(events, e) })
		return res, events, err
	}

	// ask (default): proposes a card, stores nothing
	tools := toolsFor()
	if _, ok := tools["remember"]; !ok {
		t.Fatal("remember tool missing in ask mode")
	}
	res, events, err := remember(tools, "Likes terse answers", false)
	if err != nil || !strings.Contains(res, "Proposed") || len(events) != 1 || events[0].Memory == nil || events[0].Memory.State != "proposed" {
		t.Fatalf("ask remember: %q %+v %v", res, events, err)
	}
	if ms, _ := s.store.AssistantMemories(ctx, ann); len(ms) != 0 {
		t.Fatalf("ask mode stored without confirmation: %+v", ms)
	}

	// auto: saves and says so in the chat
	if err := s.store.SetAssistantMemoryMode(ctx, ann, store.MemoryAuto); err != nil {
		t.Fatal(err)
	}
	tools = toolsFor()
	res, events, err = remember(tools, "Likes terse answers", false)
	if err != nil || !strings.Contains(res, "Remembered") || len(events) != 1 || events[0].Memory.State != "saved" || events[0].Memory.ID == 0 {
		t.Fatalf("auto remember: %q %+v %v", res, events, err)
	}
	// auto after reading outside content: demoted to a proposal
	res, events, err = remember(tools, "Planted by a log line", true)
	if err != nil || !strings.Contains(res, "Proposed") || events[0].Memory.State != "proposed" {
		t.Fatalf("foreign remember: %q %+v %v", res, events, err)
	}
	if ms, _ := s.store.AssistantMemories(ctx, ann); len(ms) != 1 {
		t.Fatalf("foreign content planted a memory: %+v", ms)
	}
	// secrets refused by the tool too
	if _, _, err := remember(tools, "password=hunter22x", false); err == nil {
		t.Fatal("remember accepted a secret")
	}
	// forget: works, refuses after outside content, unknown id errors
	ms, _ := s.store.AssistantMemories(ctx, ann)
	var events2 []assistant.Event
	if _, err := tools["forget_memory"].Run(ctx, json.RawMessage(`{"id":`+itoa64(ms[0].ID)+`}`),
		&assistant.State{ReadForeign: true}, func(e assistant.Event) { events2 = append(events2, e) }); err == nil {
		t.Fatal("forget after outside content must refuse")
	}
	res, err = tools["forget_memory"].Run(ctx, json.RawMessage(`{"id":`+itoa64(ms[0].ID)+`}`),
		&assistant.State{}, func(e assistant.Event) { events2 = append(events2, e) })
	if err != nil || !strings.Contains(res, "Forgotten") || events2[len(events2)-1].Memory.State != "forgotten" {
		t.Fatalf("forget: %q %+v %v", res, events2, err)
	}
	if _, err := tools["forget_memory"].Run(ctx, json.RawMessage(`{"id":99999}`), &assistant.State{}, func(assistant.Event) {}); err == nil {
		t.Fatal("forget of a missing id must error")
	}

	// off: no memory tools, no memory in the context
	if err := s.store.SetAssistantMemoryMode(ctx, ann, store.MemoryOff); err != nil {
		t.Fatal(err)
	}
	tools = toolsFor()
	if _, ok := tools["remember"]; ok {
		t.Fatal("remember tool exists with memory off")
	}
	if _, ok := tools["forget_memory"]; ok {
		t.Fatal("forget_memory tool exists with memory off")
	}
	if got := s.assistantMemoryContext(ctx, ann, "", ""); got != "" {
		t.Fatalf("memory context with memory off: %q", got)
	}
	// ask again: the context lists memories with ids
	if err := s.store.SetAssistantMemoryMode(ctx, ann, store.MemoryAsk); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := s.store.AddAssistantMemory(ctx, ann, "Context fact", "user"); err != nil {
		t.Fatal(err)
	}
	if got := s.assistantMemoryContext(ctx, ann, "", ""); !strings.Contains(got, "Context fact") || !strings.Contains(got, "remember") {
		t.Fatalf("memory context: %q", got)
	}
}

func quoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// Permissions are enforced where the tools are built and where actions run, not
// only hidden in the UI.
func TestAssistantPermissionEnforcement(t *testing.T) {
	s, ann, _ := patch5Server(t)
	ctx := context.Background()
	forbidden := []string{"delete_stack", "stack_down", "down", "terminal", "delete_volume",
		"restore_backup", "manage_users", "create_token", "sso", "self_update", "disk_cleanup"}
	toolsFor := func(role string, set assistantSettings) map[string]assistant.Tool {
		u := annUser(ann)
		u.Role = role
		return s.assistantTools(userReq("POST", "/api/assistant/chat", "", u), set, assistantChatReq{})
	}
	checkForbidden := func(tools map[string]assistant.Tool) {
		t.Helper()
		for _, name := range forbidden {
			if _, ok := tools[name]; ok {
				t.Errorf("forbidden tool %q exists", name)
			}
		}
	}

	// viewer: read + memory only, whatever the levels say
	set := defaultAssistantSettings()
	set.Levels = map[string]string{"stack": levelAuto, "compose": levelAuto, "generate": levelAuto}
	tools := toolsFor("viewer", set)
	for _, name := range []string{"stack_action", "propose_compose", "create_stack"} {
		if _, ok := tools[name]; ok {
			t.Errorf("viewer got action tool %q", name)
		}
	}
	if _, ok := tools["list_stacks"]; !ok {
		t.Error("viewer lost read tools")
	}
	checkForbidden(tools)

	// admin with every category off: no action tools
	set.Levels = map[string]string{"stack": levelOff, "compose": levelOff, "generate": levelOff}
	tools = toolsFor("admin", set)
	for _, name := range []string{"stack_action", "propose_compose", "create_stack"} {
		if _, ok := tools[name]; ok {
			t.Errorf("level off still offers %q", name)
		}
	}
	checkForbidden(tools)

	// data level never removes the logs tool; ask keeps it behind Allow
	set = defaultAssistantSettings()
	set.Data["logs"] = dataNever
	if _, ok := toolsFor("admin", set)["get_logs"]; ok {
		t.Error("get_logs exists with logs=never")
	}
	set.Data["logs"] = dataAsk
	tools = toolsFor("admin", set)
	logTool, ok := tools["get_logs"]
	if !ok {
		t.Fatal("get_logs missing with logs=ask")
	}
	_, err := logTool.Run(ctx, json.RawMessage(`{"hostId":"h","stack":"x"}`), &assistant.State{}, func(assistant.Event) {})
	var pn assistant.PermissionNeeded
	if err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("logs=ask without Allow: %v (%T)", err, pn)
	}

	// advise: the action answers in words, creates no draft, emits no card
	set.Levels = map[string]string{"stack": levelAdvise, "compose": levelAdvise, "generate": levelAdvise}
	r := userReq("POST", "/api/assistant/chat", "", annUser(ann))
	var events []assistant.Event
	res, err := s.assistantAct(ctx, r, set, "stack", &assistant.State{},
		store.MCPDraft{TokenName: "assistant:ann", Tool: "stack_action", HostID: "h", Stack: "x", Note: "restart"},
		assistant.Action{Kind: "stack_action", Title: "Restart stack x"},
		func(e assistant.Event) { events = append(events, e) })
	if err != nil || !strings.Contains(res, "advice only") || len(events) != 0 {
		t.Fatalf("advise act: %q %+v %v", res, events, err)
	}
	// propose: a draft card, nothing executed
	set.Levels["stack"] = levelPropose
	res, err = s.assistantAct(ctx, r, set, "stack", &assistant.State{},
		store.MCPDraft{TokenName: "assistant:ann", Tool: "stack_action", HostID: "h", Stack: "x", Note: "restart"},
		assistant.Action{Kind: "stack_action", Title: "Restart stack x"},
		func(e assistant.Event) { events = append(events, e) })
	if err != nil || !strings.Contains(res, "Proposed") || len(events) != 1 || events[0].Action == nil || events[0].Action.Done || events[0].Action.DraftID == 0 {
		t.Fatalf("propose act: %q %+v %v", res, events, err)
	}
	// auto after outside content: demoted to a proposal
	set.Levels["stack"] = levelAuto
	events = nil
	res, err = s.assistantAct(ctx, r, set, "stack", &assistant.State{ReadForeign: true},
		store.MCPDraft{TokenName: "assistant:ann", Tool: "stack_action", HostID: "h", Stack: "x", Note: "stop"},
		assistant.Action{Kind: "stack_action", Title: "Stop stack x"},
		func(e assistant.Event) { events = append(events, e) })
	if err != nil || len(events) != 1 || !events[0].Action.Demoted || events[0].Action.Done {
		t.Fatalf("auto+foreign act: %q %+v %v", res, events, err)
	}
	// stack actions stay within the allowed set
	if assistantStackActions["down"] || assistantStackActions["delete"] {
		t.Fatal("down/delete crept into assistantStackActions")
	}
}

func TestAssistantProvidersCRUDAndKeysHidden(t *testing.T) {
	s, ann, _ := patch5Server(t)
	ctx := context.Background()
	put := func(body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		s.putAssistantSettings(w, userReq("PUT", "/api/addons/assistant/settings", body, annUser(ann)))
		return w
	}
	// two OpenAI-compatible providers (OpenRouter primary) + fallback
	body := `{"providers":[
		{"id":"openrouter","name":"OpenRouter","type":"openai-compatible","baseUrl":"https://openrouter.ai/api/v1","models":["anthropic/claude-sonnet-4.5"],"onlyTicked":true},
		{"id":"groq","name":"Groq","type":"openai-compatible","baseUrl":"https://api.groq.com/openai/v1"}],
		"default":{"provider":"openrouter","model":"anthropic/claude-sonnet-4.5"},
		"fallback":{"provider":"groq","model":"llama-3.3-70b-versatile"},"fallbackEnabled":true,
		"levels":{"stack":"propose","compose":"propose","generate":"advise"},
		"data":{"logs":"ask","audit":"ask"},"autoConfirmed":{},
		"keys":{"openrouter":"sk-or-secret-1","groq":"gsk-secret-2"}}`
	w := put(body)
	if w.Code != http.StatusOK {
		t.Fatalf("put providers: %d %s", w.Code, w.Body)
	}
	for _, secret := range []string{"sk-or-secret-1", "gsk-secret-2"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("key %q came back in the settings response", secret)
		}
	}
	if !strings.Contains(w.Body.String(), `"keysSet":{"groq":true,"openrouter":true}`) {
		t.Fatalf("keysSet missing: %s", w.Body)
	}
	if got := s.providerKey(ctx, "openrouter"); got != "sk-or-secret-1" {
		t.Fatalf("stored key = %q", got)
	}
	// GET never returns keys either
	w = httptest.NewRecorder()
	s.getAssistantSettings(w, userReq("GET", "/api/addons/assistant/settings", "", annUser(ann)))
	if strings.Contains(w.Body.String(), "secret-") {
		t.Fatalf("key in GET settings: %s", w.Body)
	}
	// removing a provider + clearing its key; the fallback to it switches off
	body = `{"providers":[
		{"id":"openrouter","name":"OpenRouter","type":"openai-compatible","baseUrl":"https://openrouter.ai/api/v1","models":["anthropic/claude-sonnet-4.5"],"onlyTicked":true}],
		"default":{"provider":"openrouter","model":"anthropic/claude-sonnet-4.5"},
		"fallback":{"provider":"groq","model":"llama-3.3-70b-versatile"},"fallbackEnabled":true,
		"levels":{"stack":"propose","compose":"propose","generate":"advise"},
		"data":{"logs":"ask","audit":"ask"},"autoConfirmed":{},"clearKeys":["groq"]}`
	// the fallback pointed at the removed provider: the save works and the
	// fallback switches itself off instead of pointing nowhere
	if w := put(body); w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"fallbackEnabled":true`) {
		t.Fatalf("put with dangling fallback: %d %s", w.Code, w.Body)
	}
	if got := s.providerKey(ctx, "groq"); got != "" {
		t.Fatalf("cleared key still stored: %q", got)
	}
	if set := s.loadAssistantSettings(ctx); set.FallbackEnabled {
		t.Fatal("fallback stayed enabled without its provider")
	}
}

func TestAssistantSettingsValidationShapes(t *testing.T) {
	s, ann, _ := patch5Server(t)
	put := func(body string) int {
		w := httptest.NewRecorder()
		s.putAssistantSettings(w, userReq("PUT", "/api/addons/assistant/settings", body, annUser(ann)))
		return w.Code
	}
	base := `"levels":{"stack":"propose","compose":"propose","generate":"propose"},"data":{"logs":"ask","audit":"ask"},"autoConfirmed":{}`
	bad := map[string]string{
		"duplicate provider id":    `{"providers":[{"id":"a","name":"A","type":"ollama"},{"id":"a","name":"B","type":"ollama"}],"default":{"provider":"a","model":"m"},` + base + `}`,
		"compat without endpoint":  `{"providers":[{"id":"a","name":"A","type":"openai-compatible"}],"default":{"provider":"a","model":"m"},` + base + `}`,
		"endpoint not a URL":       `{"providers":[{"id":"a","name":"A","type":"openai-compatible","baseUrl":"openrouter"}],"default":{"provider":"a","model":"m"},` + base + `}`,
		"unknown type":             `{"providers":[{"id":"a","name":"A","type":"magic"}],"default":{"provider":"a","model":"m"},` + base + `}`,
		"no providers":             `{"providers":[],"provider":"magic","model":"m",` + base + `}`,
		"unknown level":            `{"providers":[{"id":"a","name":"A","type":"ollama"}],"default":{"provider":"a","model":"m"},"levels":{"stack":"yolo","compose":"propose","generate":"propose"},"data":{"logs":"ask","audit":"ask"},"autoConfirmed":{}}`,
		"compose auto unconfirmed": `{"providers":[{"id":"a","name":"A","type":"ollama"}],"default":{"provider":"a","model":"m"},"levels":{"stack":"propose","compose":"auto","generate":"propose"},"data":{"logs":"ask","audit":"ask"},"autoConfirmed":{}}`,
		"fallback same as default": `{"providers":[{"id":"a","name":"A","type":"ollama"}],"default":{"provider":"a","model":"m"},"fallback":{"provider":"a","model":"m"},"fallbackEnabled":true,` + base + `}`,
	}
	for name, body := range bad {
		if code := put(body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	// eleven providers
	var ps []string
	for i := 0; i < 11; i++ {
		ps = append(ps, `{"id":"p`+itoa64(int64(i))+`","name":"P","type":"ollama"}`)
	}
	if code := put(`{"providers":[` + strings.Join(ps, ",") + `],"default":{"provider":"p0","model":"m"},` + base + `}`); code != http.StatusBadRequest {
		t.Errorf("11 providers: %d, want 400", code)
	}
	// a fallback without a model or provider switches itself off on save
	for name, body := range map[string]string{
		"fallback without model": `{"providers":[{"id":"a","name":"A","type":"ollama"},{"id":"b","name":"B","type":"ollama"}],"default":{"provider":"a","model":"m"},"fallback":{"provider":"b","model":""},"fallbackEnabled":true,` + base + `}`,
		"fallback unknown":       `{"providers":[{"id":"a","name":"A","type":"ollama"}],"default":{"provider":"a","model":"m"},"fallback":{"provider":"zz","model":"m"},"fallbackEnabled":true,` + base + `}`,
	} {
		if code := put(body); code != http.StatusOK {
			t.Errorf("%s: %d, want 200 with the fallback off", name, code)
		}
		if set := s.loadAssistantSettings(context.Background()); set.FallbackEnabled {
			t.Errorf("%s: fallback stayed enabled", name)
		}
	}
	// a valid save still works after the refusals (nothing half-saved broke it)
	good := `{"providers":[{"id":"openrouter","name":"OpenRouter","type":"openai-compatible","baseUrl":"https://openrouter.ai/api/v1"}],
		"default":{"provider":"openrouter","model":"openai/gpt-5"},` + base + `}`
	if code := put(good); code != http.StatusOK {
		t.Errorf("valid save: %d", code)
	}
}
