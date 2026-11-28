package gitsync

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
)

func TestFetch(t *testing.T) {
	allowFile = true
	defer func() { allowFile = false }()
	dir := t.TempDir()
	repo, err := git.PlainInit(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	_ = repo.CreateBranch(&config.Branch{Name: "main"})
	if err := os.MkdirAll(filepath.Join(dir, "deploy"), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "deploy", "compose.yaml"), []byte("services:\n  web:\n    image: nginx\n"), 0o644)
	wt, _ := repo.Worktree()
	wt.Add("deploy/compose.yaml")
	h, err := wt.Commit("first version\n\nbody", &git.CommitOptions{Author: &object.Signature{Name: "t", Email: "t@x", When: time.Now()}})
	if err != nil {
		t.Fatal(err)
	}
	// name the branch main whatever the default was
	_ = repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName("main"), h))

	src := Source{URL: "file://" + filepath.ToSlash(dir), Branch: "main", Path: "deploy/compose.yaml"}
	res, err := Fetch(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if res.Commit != h.String() || res.Message != "first version" || res.Compose != "services:\n  web:\n    image: nginx\n" {
		t.Fatalf("result %+v", res)
	}
	src.Branch = "gone"
	if _, err := Fetch(context.Background(), src); !errors.Is(err, ErrBranchGone) {
		t.Fatalf("missing branch: %v", err)
	}
}

func TestCheckSource(t *testing.T) {
	ok := []Source{
		{URL: "https://github.com/a/b.git", Branch: "main", Path: "compose.yaml"},
		{URL: "git@github.com:a/b.git", Branch: "main", Auth: "ssh"},
	}
	for _, s := range ok {
		if err := CheckSource(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := []Source{
		{URL: "file:///etc", Branch: "main"},
		{URL: "https://x/y.git", Branch: "main", Path: "../../etc/passwd"},
		{URL: "https://x/y.git", Branch: "a..b"},
		{URL: "https://x/y.git", Branch: "main", Auth: "ssh"},
	}
	for _, s := range bad {
		if err := CheckSource(s); err == nil {
			t.Errorf("%+v accepted", s)
		}
	}
}
