package gitsync_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"filippo.io/age"
	"filippo.io/age/armor"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"

	"moorage/internal/gitsync"
	"moorage/internal/histbackup"
)

// commit adds a commit with files (path → content) to a normal repository.
func commit(t *testing.T, repo *git.Repository, dir string, files map[string]string) {
	t.Helper()
	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := wt.Add(name); err != nil {
			t.Fatal(err)
		}
	}
	sig := &object.Signature{Name: "a", Email: "a@moorage.invalid", When: time.Now()}
	if _, err := wt.Commit("save", &git.CommitOptions{Author: sig}); err != nil {
		t.Fatal(err)
	}
}

func TestEncryptedHistoryPushAndBranch(t *testing.T) {
	gitsync.AllowFileForTests(true)
	defer gitsync.AllowFileForTests(false)
	ctx := context.Background()
	dir := t.TempDir()

	srcDir := filepath.Join(dir, "src")
	src, err := git.PlainInitWithOptions(srcDir, &git.PlainInitOptions{InitOptions: git.InitOptions{DefaultBranch: plumbing.Main}})
	if err != nil {
		t.Fatal(err)
	}
	commit(t, src, srcDir, map[string]string{"web/compose.yaml": "services: {}\n", "web/.env": "PASSWORD=first-secret\n"})
	commit(t, src, srcDir, map[string]string{"web/.env": "PASSWORD=second-secret\n"})

	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	remoteDir := filepath.Join(dir, "remote.git")
	remote, err := git.PlainInit(remoteDir, true)
	if err != nil {
		t.Fatal(err)
	}
	url := "file://" + filepath.ToSlash(remoteDir)
	push := func() {
		t.Helper()
		m, err := histbackup.Mirror(filepath.Join(srcDir, ".git"), filepath.Join(dir, "mirror.git"), id.Recipient().String())
		if err != nil {
			t.Fatal(err)
		}
		if err := gitsync.Push(ctx, m, url, "token", "main", "hosts/local"); err != nil {
			t.Fatal(err)
		}
	}
	push()
	push() // nothing new
	commit(t, src, srcDir, map[string]string{"web/compose.yaml": "services:\n  a: {image: x}\n"})
	push()

	// no object on the remote may hold a plaintext secret, also not from old versions
	objs, err := remote.BlobObjects()
	if err != nil {
		t.Fatal(err)
	}
	var plain []string
	if err := objs.ForEach(func(b *object.Blob) error {
		r, err := b.Reader()
		if err != nil {
			return err
		}
		data, err := io.ReadAll(r)
		if strings.Contains(string(data), "secret") {
			t.Errorf("plaintext on the remote: %q", data)
		}
		plain = append(plain, string(data))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	ref, err := remote.Reference(plumbing.NewBranchReferenceName("hosts/local"), true)
	if err != nil {
		t.Fatal(err)
	}
	head, err := remote.CommitObject(ref.Hash())
	if err != nil {
		t.Fatal(err)
	}
	tree, _ := head.Tree()
	f, err := tree.File("web/.env.age")
	if err != nil {
		t.Fatal(err)
	}
	enc, _ := f.Contents()
	r, err := age.Decrypt(armor.NewReader(strings.NewReader(enc)), id)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := io.ReadAll(r); string(got) != "PASSWORD=second-secret\n" {
		t.Errorf("decrypted %q", got)
	}
	parent, _ := head.Parent(0)
	if pt, _ := parent.Tree(); pt != nil {
		if e, err := pt.FindEntry("web/.env.age"); err != nil || e.Hash != f.Hash {
			t.Error("an unchanged .env was encrypted again")
		}
	}

	// a service move proposes its compose change on a new branch only
	srcRef, _ := src.Head()
	source := gitsync.Source{URL: "file://" + filepath.ToSlash(srcDir), Branch: srcRef.Name().Short(), Path: "web/compose.yaml"}
	if err := gitsync.PushBranch(ctx, source, "token", "moorage/move", "stale", "new", "m"); err == nil {
		t.Error("pushed over a file that differs")
	}
	if err := gitsync.PushBranch(ctx, source, "token", "moorage/move", "services:\n  a: {image: x}\n", "services: {}\n# moved\n", "Move a"); err != nil {
		t.Fatal(err)
	}
	nref, err := src.Reference(plumbing.NewBranchReferenceName("moorage/move"), true)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := src.Head()
	if after.Hash() != srcRef.Hash() {
		t.Error("the followed branch moved")
	}
	nc, _ := src.CommitObject(nref.Hash())
	if nf, err := nc.File("web/compose.yaml"); err != nil {
		t.Fatal(err)
	} else if s, _ := nf.Contents(); !strings.Contains(s, "# moved") {
		t.Errorf("branch content %q", s)
	}
}

func TestCheckPushURLNeedsHTTPS(t *testing.T) {
	if err := gitsync.CheckPushURL("https://git.example.com/a/b.git"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"http://git.example.com/a/b.git", "https://tok@git.example.com/a/b.git", "git@example.com:a/b.git"} {
		if gitsync.CheckPushURL(bad) == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
