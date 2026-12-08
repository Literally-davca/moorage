package gitsync

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	"github.com/go-git/go-git/v5/storage/memory"
)

// Pushing is opt-in and only over https with a write token the admin gave for it. Nothing
// is ever force-pushed.

// CheckPushURL accepts the repositories Moorage can push to.
func CheckPushURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	ok := err == nil && u.Hostname() != "" && u.User == nil && u.Scheme == "https" // the write token must not travel in clear text
	if err == nil && allowFile && u.Scheme == "file" {
		ok = true
	}
	if !ok {
		return errors.New("give an https:// repository URL without a user name or token in it")
	}
	return nil
}

// Push sends the local branch from of repo to branch on the remote.
func Push(ctx context.Context, repo *git.Repository, rawURL, token, from, branch string) error {
	if err := CheckPushURL(rawURL); err != nil {
		return err
	}
	remote := git.NewRemote(repo.Storer, &config.RemoteConfig{Name: "push", URLs: []string{strings.TrimSpace(rawURL)}})
	err := remote.PushContext(ctx, &git.PushOptions{
		RemoteName: "push",
		RefSpecs:   []config.RefSpec{config.RefSpec(plumbing.NewBranchReferenceName(from) + ":" + plumbing.NewBranchReferenceName(branch))},
		Auth:       &githttp.BasicAuth{Username: "moorage", Password: token},
	})
	switch {
	case err == nil, errors.Is(err, git.NoErrAlreadyUpToDate):
		return nil
	case errors.Is(err, transport.ErrAuthenticationRequired), errors.Is(err, transport.ErrAuthorizationFailed):
		return errors.New("the repository refused the push: check that the token may write to it")
	case errors.Is(err, git.ErrNonFastForwardUpdate), strings.Contains(err.Error(), "non-fast-forward"):
		return fmt.Errorf("the branch %s on the remote has other commits; Moorage never overwrites them", branch)
	}
	return fmt.Errorf("push: %w", err)
}

// PushBranch commits content as the file src.Path on a new branch off src.Branch and pushes
// that branch with token. It refuses when the file no longer is what was expected, so a
// change never silently undoes newer commits.
func PushBranch(ctx context.Context, src Source, token, newBranch, expected, content, message string) error {
	if err := CheckSource(src); err != nil {
		return err
	}
	if err := CheckPushURL(src.URL); err != nil {
		return err
	}
	if newBranch == src.Branch {
		return errors.New("the new branch must not be the one the stack follows")
	}
	p, err := cleanPath(src.Path)
	if err != nil {
		return err
	}
	fs := memfs.New()
	repo, err := git.CloneContext(ctx, memory.NewStorage(), fs, &git.CloneOptions{
		URL:           strings.TrimSpace(src.URL),
		ReferenceName: plumbing.NewBranchReferenceName(src.Branch),
		SingleBranch:  true,
		Tags:          git.NoTags,
		Auth:          &githttp.BasicAuth{Username: "moorage", Password: token},
	})
	if err != nil {
		if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) {
			return errors.New("the repository refused access: check the token")
		}
		return fmt.Errorf("read the repository: %w", err)
	}
	wt, err := repo.Worktree()
	if err != nil {
		return err
	}
	current, err := readRepoText(wt, p, 1<<20)
	if err != nil {
		return fmt.Errorf("read %s: %w", p, err)
	}
	norm := func(s string) string { return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")) }
	if norm(current) != norm(expected) {
		return fmt.Errorf("%s in the repository differs from the stack here: sync the stack first", p)
	}
	if err := wt.Checkout(&git.CheckoutOptions{Branch: plumbing.NewBranchReferenceName(newBranch), Create: true}); err != nil {
		return err
	}
	f, err := fs.Create(p)
	if err != nil {
		return err
	}
	_, err = f.Write([]byte(content))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if _, err := wt.Add(p); err != nil {
		return err
	}
	sig := &object.Signature{Name: "Moorage", Email: "moorage@moorage.invalid", When: time.Now()}
	if _, err := wt.Commit(message, &git.CommitOptions{Author: sig}); err != nil {
		return err
	}
	return Push(ctx, repo, src.URL, token, newBranch, newBranch)
}
