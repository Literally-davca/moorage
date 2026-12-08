package updater

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

func TestPromotions(t *testing.T) {
	compose := `services:
  web:
    image: nginx:1.2.3
  db:
    image: postgres:${PG:-16.1}
  cache:
    image: redis:7.2.0
`
	rows := []store.ImageCheckRow{
		{Service: "web", Ref: "nginx:1.2.3", NewerPatch: "1.2.5", NewerTag: "1.4.0"},
		{Service: "db", Ref: "postgres:16.1", NewerTag: "16.4"},
		{Service: "cache", Ref: "redis:7.2.0", NewerTag: "7.4.0", NewerMajor: "8.0.0"},
	}
	got := func(level string, skipped map[string]string) (s string) {
		for _, p := range promotions(level, compose, rows, skipped) {
			s += p.newRef + " "
		}
		return s
	}
	for _, c := range []struct {
		level, want string
		skipped     map[string]string
	}{
		{"", "", nil},
		{store.TagPatch, "nginx:1.2.5 ", nil},
		{store.TagMinor, "redis:7.4.0 nginx:1.4.0 ", nil}, // db is built from a variable
		{store.TagMinor, "nginx:1.4.0 ", map[string]string{"tag:cache": "7.4.0"}},
	} {
		if g := got(c.level, c.skipped); g != c.want {
			t.Errorf("level %q skipped %v: got %q, want %q", c.level, c.skipped, g, c.want)
		}
	}
}

func TestTagPromotionAndRevert(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SaveUpdateSettings(ctx, store.UpdateSettings{Enabled: true, Interval: 21600, WindowStart: "03:00", WindowEnd: "05:00"}); err != nil {
		t.Fatal(err)
	}
	sum := engine.StackSummary{Name: "web", Managed: true, Status: "up", Running: 1, Total: 1}
	fh := newFakeUpdaterHost()
	fh.stacks = []engine.StackSummary{sum}
	fh.stackDetails["web"] = engine.Stack{StackSummary: sum, Compose: "services:\n  app:\n    image: nginx:1.2.3\n"}
	fh.checkResults["web"] = []engine.ServiceImage{{Service: "app", Ref: "nginx:1.2.3", Status: engine.ImageUpToDate, NewerTag: "1.4.0", NewerPatch: "1.2.5"}}
	fh.runningImgs["web"] = map[string]engine.RunningImage{"app": {Service: "app", Ref: "nginx:1.2.3", ImageID: "sha256:old"}}
	fh.afterImgs["web"] = map[string]engine.RunningImage{"app": {Service: "app", Ref: "nginx:1.2.5", ImageID: "sha256:new"}}

	upd := New(st, host.NewRegistry(fh, "local", false, st), &eventRecorder{}, slog.New(slog.NewTextHandler(io.Discard, nil)), "")
	snapshots := 0
	upd.TagSnapshot = func(context.Context, string, string) error { snapshots++; return nil }
	now := time.Date(2026, 11, 22, 3, 30, 0, 0, time.UTC)
	upd.SetClock(func() time.Time { return now })
	if err := st.SaveStackUpdatePolicy(ctx, store.StackUpdatePolicy{HostID: "local", Stack: "web", Policy: store.PolicyNotify, TagLevel: store.TagPatch}); err != nil {
		t.Fatal(err)
	}

	upd.RunScheduled(ctx)
	upd.RunScheduled(ctx) // once per window
	if snapshots != 1 || len(fh.actionsRun) != 1 || fh.actionsRun[0] != "web:up" {
		t.Fatalf("snapshots %d, actions %v", snapshots, fh.actionsRun)
	}
	if c := fh.stackDetails["web"].Compose; !strings.Contains(c, "nginx:1.2.5") {
		t.Fatalf("compose not raised:\n%s", c)
	}

	// the health check fails afterwards: tag and image go back, the version is remembered
	upd.HandleStackCheckDown("local", "web", "http", "502")
	upd.jobs.Wait()
	if c := fh.stackDetails["web"].Compose; !strings.Contains(c, "nginx:1.2.3") {
		t.Fatalf("compose not reverted:\n%s", c)
	}
	if len(fh.rollbacksRun) != 1 || fh.rollbacksRun[0]["app"].Ref != "nginx:1.2.3" || fh.rollbacksRun[0]["app"].OldID != "sha256:old" {
		t.Fatalf("rollback targets %v", fh.rollbacksRun)
	}
	pol, _ := st.StackUpdatePolicy(ctx, "local", "web")
	if pol.SkippedDigests["tag:app"] != "1.2.5" || pol.TagLevel != store.TagPatch {
		t.Fatalf("policy %+v", pol)
	}
	fh.runningImgs["web"] = map[string]engine.RunningImage{"app": {Service: "app", Ref: "nginx:1.2.3", ImageID: "sha256:old"}}
	now = now.Add(24 * time.Hour)
	upd.RunScheduled(ctx)
	if len(fh.actionsRun) != 1 {
		t.Fatalf("a rolled-back version was tried again: %v", fh.actionsRun)
	}
}
