package store

import (
	"context"
	"testing"
)

func TestGitStacks(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	g := GitStack{HostID: "local", Stack: "shop", URL: "https://git.example.com/a/shop.git", Branch: "main", Path: "compose.yaml",
		Auth: "token", Secret: "t0k", AutoDeploy: true, WebhookHash: "abc"}
	if err := s.SaveGitStack(ctx, g); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.GitStackOf(ctx, "local", "shop")
	if err != nil || !ok || got.Secret != "t0k" || !got.AutoDeploy || !got.LastCheck.IsZero() {
		t.Fatalf("got %+v, %v, %v", got, ok, err)
	}
	if w, ok, _ := s.GitStackByWebhook(ctx, "abc"); !ok || w.Stack != "shop" {
		t.Fatalf("by webhook: %+v", w)
	}
	if _, ok, _ := s.GitStackByWebhook(ctx, ""); ok {
		t.Fatal("an empty hash must match nothing")
	}
	_ = s.DeleteGitStack(ctx, "local", "shop")
	if _, ok, _ := s.GitStackOf(ctx, "local", "shop"); ok {
		t.Fatal("still linked")
	}
}
