package store

import (
	"context"
	"testing"
	"time"
)

func TestHAApprovalsDeduplicateExpireAndDecideOnce(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	now := time.Now()
	req := HAApproval{HostID: "local", Stack: "web", Action: "stop", Created: now, Expires: now.Add(15 * time.Minute)}
	for i, want := range []bool{true, false} {
		if got, err := st.QueueHAApproval(ctx, req); err != nil || got != want {
			t.Fatalf("press %d: %v %v", i, got, err)
		}
	}
	list, _ := st.PendingHAApprovals(ctx, now)
	if len(list) != 1 {
		t.Fatalf("%+v", list)
	}
	if _, ok, _ := st.DecideHAApproval(ctx, list[0].ID, "approved", "alice", now); !ok {
		t.Fatal("first admin lost")
	}
	if _, ok, _ := st.DecideHAApproval(ctx, list[0].ID, "approved", "bob", now); ok {
		t.Fatal("it ran twice")
	}
	if _, err := st.QueueHAApproval(ctx, req); err != nil {
		t.Fatal(err)
	}
	later := now.Add(16 * time.Minute)
	list, _ = st.PendingHAApprovals(ctx, now)
	if _, ok, _ := st.DecideHAApproval(ctx, list[0].ID, "approved", "alice", later); ok {
		t.Fatal("an expired request was approved")
	}
	if expired, err := st.ExpireHAApprovals(ctx, later); err != nil || len(expired) != 1 {
		t.Fatalf("%+v %v", expired, err)
	}
}
