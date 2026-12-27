package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// Patch 7 store level: scoped memories, chat history, pruning, isolation.

func memoryStore(t *testing.T) (*Store, int64, int64) {
	t.Helper()
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ann, ben := memoryUsers(t, st)
	return st, ann, ben
}

func TestAssistantMemoryScopes(t *testing.T) {
	st, ann, ben := memoryStore(t)
	ctx := context.Background()

	g, created, _, err := st.AddAssistantMemory(ctx, ann, "Prefers Czech", "user")
	if err != nil || !created || g.Scope != MemoryGlobal || g.Stack != "" {
		t.Fatalf("global: %+v %v %v", g, created, err)
	}
	// the same text per stack is a second memory, not a duplicate
	sc, created, _, err := st.AddAssistantMemoryScoped(ctx, ann, "prefers czech", "user", MemoryStack, "ep-pi", "beszel")
	if err != nil || !created || sc.Scope != MemoryStack || sc.HostID != "ep-pi" || sc.Stack != "beszel" {
		t.Fatalf("stack: %+v %v %v", sc, created, err)
	}
	// a duplicate inside the same scope folds; another host is another scope
	if _, created, _, _ := st.AddAssistantMemoryScoped(ctx, ann, "Prefers Czech", "assistant", MemoryStack, "ep-pi", "beszel"); created {
		t.Fatal("same-scope duplicate created a row")
	}
	if _, created, _, _ := st.AddAssistantMemoryScoped(ctx, ann, "Prefers Czech", "user", MemoryStack, "ep-vps", "beszel"); !created {
		t.Fatal("same stack name on another host folded into the first")
	}
	// unknown scope / stack scope without a stack normalize to global
	n, _, _, err := st.AddAssistantMemoryScoped(ctx, ann, "Odd shape", "user", "weird", "ep-pi", "beszel")
	if err != nil || n.Scope != MemoryGlobal || n.HostID != "" || n.Stack != "" {
		t.Fatalf("normalize unknown: %+v %v", n, err)
	}
	n2, _, _, err := st.AddAssistantMemoryScoped(ctx, ann, "No stack named", "user", MemoryStack, "ep-pi", " ")
	if err != nil || n2.Scope != MemoryGlobal {
		t.Fatalf("normalize stackless: %+v %v", n2, err)
	}
	// moving a memory between scopes, and text-only update keeps the scope
	moved, err := st.UpdateAssistantMemoryScoped(ctx, ann, g.ID, "Prefers Czech", MemoryStack, "ep-pi", "immich")
	if err != nil || moved.Scope != MemoryStack || moved.Stack != "immich" {
		t.Fatalf("move: %+v %v", moved, err)
	}
	kept, err := st.UpdateAssistantMemory(ctx, ann, sc.ID, "Prefers short Czech")
	if err != nil || kept.Scope != MemoryStack || kept.Stack != "beszel" {
		t.Fatalf("text-only update lost scope: %+v %v", kept, err)
	}
	// another user neither sees nor moves them
	if ms, _ := st.AssistantMemories(ctx, ben); len(ms) != 0 {
		t.Fatalf("ben sees ann's memories: %+v", ms)
	}
	if _, err := st.UpdateAssistantMemoryScoped(ctx, ben, sc.ID, "hijack", MemoryGlobal, "", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ben moves ann's memory: %v", err)
	}
}

func TestAssistantChatsStore(t *testing.T) {
	st, ann, ben := memoryStore(t)
	ctx := context.Background()
	msgs := []AssistantChatMessage{
		{Role: "user", Text: "Why is beszel down?\nIt worked yesterday."},
		{Role: "assistant", Text: "It was OOM-killed."},
	}
	chat, err := st.SaveAssistantChat(ctx, ann, 0, "ep-pi", "beszel", msgs)
	if err != nil || chat.ID == 0 || chat.Title != "Why is beszel down? It worked yesterday." || chat.MessageCount != 2 {
		t.Fatalf("save: %+v %v", chat, err)
	}
	got, gotMsgs, err := st.AssistantChatWithMessages(ctx, ann, chat.ID)
	if err != nil || got.Stack != "beszel" || len(gotMsgs) != 2 || gotMsgs[1].Text != "It was OOM-killed." {
		t.Fatalf("read back: %+v %+v %v", got, gotMsgs, err)
	}
	// replace in place: same id, new transcript and title
	chat2, err := st.SaveAssistantChat(ctx, ann, chat.ID, "ep-pi", "beszel",
		append(msgs, AssistantChatMessage{Role: "user", Text: "Raise the limit?"}))
	if err != nil || chat2.ID != chat.ID || chat2.MessageCount != 3 {
		t.Fatalf("replace: %+v %v", chat2, err)
	}
	// isolation: ben cannot read, replace or delete ann's chat
	if _, _, err := st.AssistantChatWithMessages(ctx, ben, chat.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ben reads ann's chat: %v", err)
	}
	if _, err := st.SaveAssistantChat(ctx, ben, chat.ID, "", "", msgs); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ben replaces ann's chat: %v", err)
	}
	if err := st.DeleteAssistantChat(ctx, ben, chat.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ben deletes ann's chat: %v", err)
	}
	if chats, _ := st.AssistantChats(ctx, ben); len(chats) != 0 {
		t.Fatalf("ben lists ann's chats: %+v", chats)
	}
	// a transcript past the message cap keeps the newest messages
	many := make([]AssistantChatMessage, 0, MaxAssistantChatMessages+5)
	for i := 0; i < MaxAssistantChatMessages+5; i++ {
		many = append(many, AssistantChatMessage{Role: "user", Text: fmt.Sprintf("m%d", i)})
	}
	big, err := st.SaveAssistantChat(ctx, ann, 0, "", "", many)
	if err != nil || big.MessageCount != MaxAssistantChatMessages {
		t.Fatalf("cap: %+v %v", big, err)
	}
	_, bigMsgs, _ := st.AssistantChatWithMessages(ctx, ann, big.ID)
	if bigMsgs[0].Text != "m5" {
		t.Fatalf("cap kept the wrong end: %q", bigMsgs[0].Text)
	}
	// delete + clear
	if err := st.DeleteAssistantChat(ctx, ann, big.ID); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ClearAssistantChats(ctx, ann); err != nil || n != 1 {
		t.Fatalf("clear: %d %v", n, err)
	}
}

func TestAssistantChatsPruneAndTitle(t *testing.T) {
	st, ann, _ := memoryStore(t)
	ctx := context.Background()
	var first int64
	for i := 0; i < MaxAssistantChats+3; i++ {
		c, err := st.SaveAssistantChat(ctx, ann, 0, "", "",
			[]AssistantChatMessage{{Role: "user", Text: fmt.Sprintf("chat %d", i)}})
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = c.ID
		}
	}
	chats, err := st.AssistantChats(ctx, ann)
	if err != nil || len(chats) != MaxAssistantChats {
		t.Fatalf("prune: %d chats, %v", len(chats), err)
	}
	if _, _, err := st.AssistantChatWithMessages(ctx, ann, first); !errors.Is(err, ErrNotFound) {
		t.Fatalf("oldest chat survived pruning: %v", err)
	}
	if chats[0].Title != fmt.Sprintf("chat %d", MaxAssistantChats+2) {
		t.Fatalf("newest first: %q", chats[0].Title)
	}
	// title shapes: assistant-first, long, blank
	if got := ChatTitle([]AssistantChatMessage{{Role: "assistant", Text: "hi"}}); got != "" {
		t.Fatalf("assistant-only title %q", got)
	}
	long := ChatTitle([]AssistantChatMessage{{Role: "user", Text: strings.Repeat("ž", 200)}})
	if len([]rune(long)) != 81 || !strings.HasSuffix(long, "…") {
		t.Fatalf("long title: %d runes %q", len([]rune(long)), long)
	}
}

// Reopening the database re-runs migrate() as a no-op: the Patch 7 columns and
// tables and their rows survive, and schema_version does not move.
func TestAssistantPatch7MigrationReopen(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	ann, _ := memoryUsers(t, st)
	ctx := context.Background()
	if _, _, _, err := st.AddAssistantMemoryScoped(ctx, ann, "beszel needs 1 GB", "user", MemoryStack, "ep-pi", "beszel"); err != nil {
		t.Fatal(err)
	}
	chat, err := st.SaveAssistantChat(ctx, ann, 0, "ep-pi", "beszel",
		[]AssistantChatMessage{{Role: "user", Text: "hi"}})
	if err != nil {
		t.Fatal(err)
	}
	var v1 int
	if err := st.db.QueryRow(`SELECT MAX(v) FROM schema_version`).Scan(&v1); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var v2 int
	if err := st.db.QueryRow(`SELECT MAX(v) FROM schema_version`).Scan(&v2); err != nil {
		t.Fatal(err)
	}
	if v1 != v2 || v2 != len(migrations) {
		t.Fatalf("schema version moved on reopen: %d -> %d (migrations %d)", v1, v2, len(migrations))
	}
	ms, err := st.AssistantMemories(ctx, ann)
	if err != nil || len(ms) != 1 || ms[0].Scope != MemoryStack || ms[0].Stack != "beszel" {
		t.Fatalf("memories after reopen: %+v %v", ms, err)
	}
	if _, msgs, err := st.AssistantChatWithMessages(ctx, ann, chat.ID); err != nil || len(msgs) != 1 {
		t.Fatalf("chat after reopen: %+v %v", msgs, err)
	}
}
