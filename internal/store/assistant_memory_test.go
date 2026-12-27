package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func memoryUsers(t *testing.T, st *Store) (ann, ben int64) {
	t.Helper()
	ctx := context.Background()
	ids := map[string]int64{}
	for _, name := range []string{"ann", "ben"} {
		if err := st.UpsertPendingUser(ctx, User{Username: name, PasswordHash: "x", Role: "viewer", TOTPSecret: "JBSWY3DPEHPK3PXP"}); err != nil {
			t.Fatal(err)
		}
		u, err := st.UserByName(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		ids[name] = u.ID
	}
	return ids["ann"], ids["ben"]
}

// Memories belong to one user: list, edit, delete and clear never touch another
// user's, duplicates collapse, the cap holds, and deleting the user cascades.
func TestAssistantMemoryCRUDAndIsolation(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ann, ben := memoryUsers(t, st)

	m, created, ok, err := st.AddAssistantMemory(ctx, ann, "Prefers Czech answers", "user")
	if err != nil || !created || !ok || m.ID == 0 {
		t.Fatalf("add: %+v created=%v ok=%v err=%v", m, created, ok, err)
	}
	dup, created, ok, err := st.AddAssistantMemory(ctx, ann, "prefers czech answers", "assistant")
	if err != nil || created || !ok || dup.ID != m.ID {
		t.Fatalf("duplicate must collapse: %+v created=%v ok=%v err=%v", dup, created, ok, err)
	}
	if _, _, _, err := st.AddAssistantMemory(ctx, ben, "Ben's own fact", "user"); err != nil {
		t.Fatal(err)
	}
	if ms, _ := st.AssistantMemories(ctx, ann); len(ms) != 1 || ms[0].Text != "Prefers Czech answers" {
		t.Fatalf("ann memories: %+v", ms)
	}
	if _, err := st.UpdateAssistantMemory(ctx, ben, m.ID, "hijacked"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user edited a memory: %v", err)
	}
	if err := st.DeleteAssistantMemory(ctx, ben, m.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another user deleted a memory: %v", err)
	}
	upd, err := st.UpdateAssistantMemory(ctx, ann, m.ID, "Prefers short Czech answers")
	if err != nil || upd.Text != "Prefers short Czech answers" || upd.Source != "user" {
		t.Fatalf("update: %+v %v", upd, err)
	}
	if n, err := st.ClearAssistantMemories(ctx, ben); err != nil || n != 1 {
		t.Fatalf("clear ben: %d %v", n, err)
	}
	if ms, _ := st.AssistantMemories(ctx, ann); len(ms) != 1 {
		t.Fatalf("clearing ben touched ann: %+v", ms)
	}
	if err := st.DeleteAssistantMemory(ctx, ann, m.ID); err != nil {
		t.Fatal(err)
	}
	if ms, _ := st.AssistantMemories(ctx, ann); len(ms) != 0 {
		t.Fatalf("after delete: %+v", ms)
	}
	// cascade: the user's memories and mode go with the account
	if _, _, _, err := st.AddAssistantMemory(ctx, ann, "gone soon", "user"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAssistantMemoryMode(ctx, ann, MemoryAuto); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteUser(ctx, ann); err != nil {
		t.Fatal(err)
	}
	if ms, _ := st.AssistantMemories(ctx, ann); len(ms) != 0 {
		t.Fatalf("memories survived the user: %+v", ms)
	}
}

func TestAssistantMemoryCapAndMode(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	ann, _ := memoryUsers(t, st)

	if mode, err := st.AssistantMemoryMode(ctx, ann); err != nil || mode != MemoryAsk {
		t.Fatalf("default mode = %q, %v; want ask", mode, err)
	}
	for _, mode := range []string{MemoryAuto, MemoryOff, MemoryAsk} {
		if err := st.SetAssistantMemoryMode(ctx, ann, mode); err != nil {
			t.Fatal(err)
		}
		if got, _ := st.AssistantMemoryMode(ctx, ann); got != mode {
			t.Fatalf("mode = %q, want %q", got, mode)
		}
	}
	for i := 0; i < MaxAssistantMemories; i++ {
		if _, created, ok, err := st.AddAssistantMemory(ctx, ann, fmt.Sprintf("fact %d", i), "user"); err != nil || !created || !ok {
			t.Fatalf("add %d: created=%v ok=%v err=%v", i, created, ok, err)
		}
	}
	if _, created, ok, err := st.AddAssistantMemory(ctx, ann, "one too many", "user"); err != nil || created || ok {
		t.Fatalf("past the cap: created=%v ok=%v err=%v", created, ok, err)
	}
	// a duplicate still answers at the cap instead of pretending to store
	if _, created, ok, err := st.AddAssistantMemory(ctx, ann, "fact 0", "user"); err != nil || created || !ok {
		t.Fatalf("duplicate at the cap: created=%v ok=%v err=%v", created, ok, err)
	}
}
