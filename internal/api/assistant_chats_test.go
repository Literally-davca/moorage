package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"moorage/internal/assistant"
	"moorage/internal/auth"
	"moorage/internal/store"
)

// Patch 7: memory scope through the API and the remember tool, the memory
// context filter, and chat history CRUD with per-user isolation.

func benUser(id int64) auth.User {
	return auth.User{ID: id, Username: "ben", Role: "viewer", Source: "local"}
}

func TestAssistantMemoryScopeHandlers(t *testing.T) {
	s, ann, ben := patch5Server(t)
	call := func(h http.HandlerFunc, method, path, body string, u auth.User) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		h(w, userReq(method, path, body, u))
		return w
	}
	// per-stack create carries its identity back
	w := call(s.createAssistantMemory, "POST", "/api/assistant/memory",
		`{"text":"beszel needs 1 GB","scope":"stack","hostId":"ep-pi","stack":"beszel"}`, annUser(ann))
	if w.Code != http.StatusCreated || !strings.Contains(w.Body.String(), `"scope":"stack"`) ||
		!strings.Contains(w.Body.String(), `"stack":"beszel"`) {
		t.Fatalf("stack create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Memory store.AssistantMemory `json:"memory"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	id := created.Memory.ID
	// bad shapes: unknown scope, stack scope without a stack, secret in stack scope
	for _, body := range []string{
		`{"text":"x","scope":"host"}`,
		`{"text":"x","scope":"stack"}`,
		`{"text":"x","scope":"stack","stack":"  "}`,
		`{"text":"password=hunter2","scope":"stack","stack":"beszel"}`,
		`{"text":"x","scope":"stack","stack":"` + strings.Repeat("s", 129) + `"}`,
	} {
		if w := call(s.createAssistantMemory, "POST", "/api/assistant/memory", body, annUser(ann)); w.Code != http.StatusBadRequest {
			t.Errorf("create %s: %d, want 400", body, w.Code)
		}
	}
	// global create ignores a stray stack identity instead of storing it
	w = call(s.createAssistantMemory, "POST", "/api/assistant/memory",
		`{"text":"global fact","scope":"global","hostId":"ep-pi","stack":"beszel"}`, annUser(ann))
	if w.Code != http.StatusCreated || strings.Contains(w.Body.String(), `"stack":"beszel"`) {
		t.Fatalf("global create: %d %s", w.Code, w.Body)
	}
	// moving to global through update; text-only update keeps the scope
	put := userReq("PUT", "/api/assistant/memory/x", `{"text":"beszel needs 1 GB","scope":"global"}`, annUser(ann))
	put.SetPathValue("id", itoa64(id))
	w = httptest.NewRecorder()
	s.updateAssistantMemory(w, put)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"scope":"global"`) {
		t.Fatalf("move to global: %d %s", w.Code, w.Body)
	}
	// ben still sees none of it
	w = call(s.listAssistantMemory, "GET", "/api/assistant/memory", "", benUser(ben))
	if strings.Contains(w.Body.String(), "beszel needs") || strings.Contains(w.Body.String(), "global fact") {
		t.Fatalf("ben sees ann's memories: %s", w.Body)
	}
}

func TestAssistantMemoryContextScopeFilter(t *testing.T) {
	s, ann, _ := patch5Server(t)
	ctx := context.Background()
	add := func(text, scope, host, stack string) {
		if _, _, _, err := s.store.AddAssistantMemoryScoped(ctx, ann, text, "user", scope, host, stack); err != nil {
			t.Fatal(err)
		}
	}
	add("global fact", store.MemoryGlobal, "", "")
	add("beszel fact", store.MemoryStack, "ep-pi", "beszel")
	add("immich fact", store.MemoryStack, "ep-pi", "immich")
	add("hostless beszel fact", store.MemoryStack, "", "beszel")

	home := s.assistantMemoryContext(ctx, ann, "", "")
	if !strings.Contains(home, "global fact") || strings.Contains(home, "beszel fact") || strings.Contains(home, "immich fact") {
		t.Fatalf("no-stack context:\n%s", home)
	}
	onBeszel := s.assistantMemoryContext(ctx, ann, "ep-pi", "beszel")
	for _, want := range []string{"global fact", "(stack beszel) beszel fact", "hostless beszel fact"} {
		if !strings.Contains(onBeszel, want) {
			t.Fatalf("beszel context misses %q:\n%s", want, onBeszel)
		}
	}
	if strings.Contains(onBeszel, "immich fact") {
		t.Fatalf("beszel context leaks immich:\n%s", onBeszel)
	}
	otherHost := s.assistantMemoryContext(ctx, ann, "ep-vps", "beszel")
	if strings.Contains(otherHost, "(stack beszel) beszel fact") || !strings.Contains(otherHost, "hostless beszel fact") {
		t.Fatalf("other-host context:\n%s", otherHost)
	}
}

func TestRememberToolScope(t *testing.T) {
	s, ann, _ := patch5Server(t)
	ctx := context.Background()
	req := assistantChatReq{}
	req.Context.HostID, req.Context.Stack = "ep-pi", "beszel"
	tools := s.assistantTools(userReq("POST", "/api/assistant/chat", "", annUser(ann)), defaultAssistantSettings(), req)
	remember := tools["remember"].Run
	run := func(in string) ([]assistant.Event, error) {
		var events []assistant.Event
		_, err := remember(ctx, json.RawMessage(in), &assistant.State{}, func(e assistant.Event) { events = append(events, e) })
		return events, err
	}
	// ask mode (default): a stack proposal defaults to the open stack and stores nothing
	events, err := run(`{"text":"beszel needs 1 GB","scope":"stack"}`)
	if err != nil || len(events) != 1 || events[0].Memory == nil ||
		events[0].Memory.State != "proposed" || events[0].Memory.Scope != "stack" ||
		events[0].Memory.Stack != "beszel" || events[0].Memory.HostID != "ep-pi" {
		t.Fatalf("stack proposal: %+v %v", events, err)
	}
	if ms, _ := s.store.AssistantMemories(ctx, ann); len(ms) != 0 {
		t.Fatalf("proposal stored: %+v", ms)
	}
	// a named other stack keeps no host; unknown scope and secrets are refused
	events, err = run(`{"text":"immich is photos","scope":"stack","stack":"immich"}`)
	if err != nil || events[0].Memory.Stack != "immich" || events[0].Memory.HostID != "" {
		t.Fatalf("named stack proposal: %+v %v", events, err)
	}
	for _, in := range []string{
		`{"text":"x","scope":"host"}`,
		`{"text":"password=hunter2","scope":"stack"}`,
		`{"text":"x","scope":"stack","stack":"` + strings.Repeat("s", 200) + `"}`,
	} {
		if _, err := run(in); err == nil {
			t.Errorf("remember %s accepted", in)
		}
	}
	// auto mode saves with the scope
	if err := s.store.SetAssistantMemoryMode(ctx, ann, store.MemoryAuto); err != nil {
		t.Fatal(err)
	}
	tools = s.assistantTools(userReq("POST", "/api/assistant/chat", "", annUser(ann)), defaultAssistantSettings(), req)
	events = nil
	_, err = tools["remember"].Run(ctx, json.RawMessage(`{"text":"beszel needs 1 GB","scope":"stack"}`),
		&assistant.State{}, func(e assistant.Event) { events = append(events, e) })
	if err != nil || len(events) != 1 || events[0].Memory.State != "saved" {
		t.Fatalf("auto stack save: %+v %v", events, err)
	}
	ms, _ := s.store.AssistantMemories(ctx, ann)
	if len(ms) != 1 || ms[0].Scope != store.MemoryStack || ms[0].Stack != "beszel" {
		t.Fatalf("auto stored: %+v", ms)
	}
}

func TestCleanChatSaveShapes(t *testing.T) {
	mk := func(pairs ...string) assistantChatSaveReq {
		var req assistantChatSaveReq
		for i := 0; i < len(pairs); i += 2 {
			req.Messages = append(req.Messages, struct {
				Role string `json:"role"`
				Text string `json:"text"`
			}{pairs[i], pairs[i+1]})
		}
		return req
	}
	if _, _, msgs, msg := cleanChatSave(mk("user", "hi", "assistant", "hello")); msg != "" || len(msgs) != 2 {
		t.Fatalf("valid: %v %q", msgs, msg)
	}
	bad := []assistantChatSaveReq{
		mk(),
		mk("system", "hi"),
		mk("user", "  "),
		mk("user", strings.Repeat("x", assistantMaxMessageBytes+1)),
	}
	tooMany := mk()
	for i := 0; i < store.MaxAssistantChatMessages+1; i++ {
		tooMany.Messages = append(tooMany.Messages, struct {
			Role string `json:"role"`
			Text string `json:"text"`
		}{"user", "x"})
	}
	bad = append(bad, tooMany)
	longStack := mk("user", "hi")
	longStack.Stack = strings.Repeat("s", 129)
	bad = append(bad, longStack)
	for i, req := range bad {
		if _, _, _, msg := cleanChatSave(req); msg == "" {
			t.Errorf("bad shape %d accepted", i)
		}
	}
}

func TestAssistantChatHistoryHandlers(t *testing.T) {
	s, ann, ben := patch5Server(t)
	call := func(h http.HandlerFunc, method, path, body, id string, u auth.User) *httptest.ResponseRecorder {
		r := userReq(method, path, body, u)
		if id != "" {
			r.SetPathValue("id", id)
		}
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	body := `{"hostId":"ep-pi","stack":"beszel","messages":[{"role":"user","text":"Why is beszel down?"},{"role":"assistant","text":"OOM."}]}`
	w := call(s.saveAssistantChat, "POST", "/api/assistant/chats", body, "", annUser(ann))
	if w.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	var created struct {
		Chat store.AssistantChat `json:"chat"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &created)
	id := itoa64(created.Chat.ID)
	if created.Chat.Title != "Why is beszel down?" || created.Chat.MessageCount != 2 {
		t.Fatalf("created: %+v", created.Chat)
	}
	// list + open as ann; ben gets an empty list and 404s
	w = call(s.listAssistantChats, "GET", "/api/assistant/chats", "", "", annUser(ann))
	if !strings.Contains(w.Body.String(), "Why is beszel down?") {
		t.Fatalf("list: %s", w.Body)
	}
	w = call(s.listAssistantChats, "GET", "/api/assistant/chats", "", "", benUser(ben))
	if strings.Contains(w.Body.String(), "beszel") {
		t.Fatalf("ben lists ann's chats: %s", w.Body)
	}
	if w := call(s.getAssistantChat, "GET", "/api/assistant/chats/x", "", id, benUser(ben)); w.Code != http.StatusNotFound {
		t.Fatalf("ben opens ann's chat: %d", w.Code)
	}
	if w := call(s.saveAssistantChat, "PUT", "/api/assistant/chats/x", body, id, benUser(ben)); w.Code != http.StatusNotFound {
		t.Fatalf("ben overwrites ann's chat: %d", w.Code)
	}
	if w := call(s.deleteAssistantChat, "DELETE", "/api/assistant/chats/x", "", id, benUser(ben)); w.Code != http.StatusNotFound {
		t.Fatalf("ben deletes ann's chat: %d", w.Code)
	}
	w = call(s.getAssistantChat, "GET", "/api/assistant/chats/x", "", id, annUser(ann))
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"text":"OOM."`) {
		t.Fatalf("open: %d %s", w.Code, w.Body)
	}
	// continue: PUT replaces the transcript
	body2 := `{"hostId":"ep-pi","stack":"beszel","messages":[{"role":"user","text":"Why is beszel down?"},{"role":"assistant","text":"OOM."},{"role":"user","text":"Raise it?"}]}`
	if w := call(s.saveAssistantChat, "PUT", "/api/assistant/chats/x", body2, id, annUser(ann)); w.Code != http.StatusOK ||
		!strings.Contains(w.Body.String(), `"messageCount":3`) {
		t.Fatalf("continue: %d %s", w.Code, w.Body)
	}
	// bad shapes and ids
	for _, b := range []string{`{}`, `{"messages":[{"role":"tool","text":"x"}]}`, `{"messages":[{"role":"user","text":""}]}`, `not json`} {
		if w := call(s.saveAssistantChat, "POST", "/api/assistant/chats", b, "", annUser(ann)); w.Code != http.StatusBadRequest {
			t.Errorf("save %s: %d, want 400", b, w.Code)
		}
	}
	if w := call(s.getAssistantChat, "GET", "/api/assistant/chats/x", "", "abc", annUser(ann)); w.Code != http.StatusBadRequest {
		t.Fatalf("bad id: %d", w.Code)
	}
	if w := call(s.getAssistantChat, "GET", "/api/assistant/chats/x", "", "999999", annUser(ann)); w.Code != http.StatusNotFound {
		t.Fatalf("missing id: %d", w.Code)
	}
	// tokens/CLI/demo have no history
	for _, u := range []auth.User{
		{ID: ann, Username: "token:x", Role: "admin", Source: "token"},
		{ID: 0, Username: "cli:local", Role: "admin", Source: "local"},
	} {
		if w := call(s.listAssistantChats, "GET", "/api/assistant/chats", "", "", u); w.Code != http.StatusForbidden {
			t.Errorf("history for %+v: %d, want 403", u, w.Code)
		}
	}
	// delete, then clear
	if w := call(s.deleteAssistantChat, "DELETE", "/api/assistant/chats/x", "", id, annUser(ann)); w.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	call(s.saveAssistantChat, "POST", "/api/assistant/chats", body, "", annUser(ann))
	w = call(s.clearAssistantChats, "DELETE", "/api/assistant/chats", "", "", annUser(ann))
	if !strings.Contains(w.Body.String(), `"deleted":1`) {
		t.Fatalf("clear: %s", w.Body)
	}
}
