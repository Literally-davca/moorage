// Package gitsync reads a stack's compose file from a Git repository (M21G GitOps). The
// clone is shallow and in memory: nothing of the repository is kept on disk.
package gitsync

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"path"
	"strings"

	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	xssh "golang.org/x/crypto/ssh"
)

// Source says where the compose file lives.
type Source struct {
	URL    string
	Branch string
	Path   string // compose file inside the repository
	Auth   string // none | token | ssh
	Secret string // the token, or the private deploy key (PEM)
	// HostKey is the pinned SSH host key (base64); "" pins the one seen now (trust on
	// first use), so a later different key is refused.
	HostKey string
}

// Result is what a sync read.
type Result struct {
	Commit  string
	Message string
	Compose string
	HostKey string // the SSH host key to pin (ssh only)
}

// allowFile lets the tests clone a local repository; Moorage itself only fetches over the
// network, so an admin can't read files on the hub through a file:// link.
var allowFile = false

// ErrBranchGone: the branch doesn't exist (deleted, or a typo).
var ErrBranchGone = errors.New("the branch doesn't exist in the repository")

// CheckSource validates what a user typed before anything is fetched.
func CheckSource(src Source) error {
	u := strings.TrimSpace(src.URL)
	switch {
	case strings.HasPrefix(u, "https://"), strings.HasPrefix(u, "http://"), strings.HasPrefix(u, "ssh://"):
	case scpLike(u):
	case allowFile && strings.HasPrefix(u, "file://"):
	default:
		return errors.New("the repository URL must start with https://, ssh:// or be like git@host:owner/repo.git")
	}
	if src.Auth == "ssh" && !(strings.HasPrefix(u, "ssh://") || scpLike(u)) {
		return errors.New("a deploy key needs an SSH URL (git@host:owner/repo.git)")
	}
	if _, err := cleanPath(src.Path); err != nil {
		return err
	}
	if src.Branch == "" || strings.ContainsAny(src.Branch, " ~^:?*[\\") || strings.Contains(src.Branch, "..") {
		return errors.New("give a valid branch name")
	}
	return nil
}

func scpLike(u string) bool {
	at, colon := strings.Index(u, "@"), strings.Index(u, ":")
	return at > 0 && colon > at && !strings.Contains(u[:colon], "/")
}

func cleanPath(p string) (string, error) {
	if p == "" {
		p = "compose.yaml"
	}
	c := path.Clean(strings.TrimPrefix(p, "/"))
	if c == "." || c == ".." || strings.HasPrefix(c, "../") || strings.Contains(p, "\\") {
		return "", errors.New("the compose path must be a file inside the repository, like deploy/compose.yaml")
	}
	return c, nil
}

// Fetch clones the branch (depth 1, in memory) and reads the compose file.
func Fetch(ctx context.Context, src Source) (Result, error) {
	if err := CheckSource(src); err != nil {
		return Result{}, err
	}
	p, _ := cleanPath(src.Path)
	var res Result
	opts := &git.CloneOptions{
		URL:           strings.TrimSpace(src.URL),
		ReferenceName: plumbing.NewBranchReferenceName(src.Branch),
		SingleBranch:  true,
		Depth:         1,
		Tags:          git.NoTags,
	}
	switch src.Auth {
	case "token":
		opts.Auth = &githttp.BasicAuth{Username: "moorage", Password: src.Secret}
	case "ssh":
		keys, err := gitssh.NewPublicKeys("git", []byte(src.Secret), "")
		if err != nil {
			return res, fmt.Errorf("the deploy key can't be read: %w", err)
		}
		keys.HostKeyCallback = func(_ string, _ net.Addr, key xssh.PublicKey) error {
			seen := base64.StdEncoding.EncodeToString(key.Marshal())
			if src.HostKey != "" && src.HostKey != seen {
				return errors.New("the server's SSH host key changed since the link was made – check the server, then link the stack again")
			}
			res.HostKey = seen
			return nil
		}
		opts.Auth = keys
	}
	repo, err := git.CloneContext(ctx, memory.NewStorage(), memfs.New(), opts)
	if err != nil {
		var nre git.NoMatchingRefSpecError
		if errors.As(err, &nre) || errors.Is(err, plumbing.ErrReferenceNotFound) || strings.Contains(err.Error(), "couldn't find remote ref") {
			return res, ErrBranchGone
		}
		if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) {
			return res, errors.New("the repository refused access – check the token or deploy key")
		}
		return res, err
	}
	head, err := repo.Head()
	if err != nil {
		return res, err
	}
	c, err := repo.CommitObject(head.Hash())
	if err != nil {
		return res, err
	}
	res.Commit, res.Message = head.Hash().String(), strings.TrimSpace(strings.SplitN(c.Message, "\n", 2)[0])
	wt, err := repo.Worktree()
	if err != nil {
		return res, err
	}
	f, err := wt.Filesystem.Open(p)
	if err != nil {
		return res, fmt.Errorf("%s isn't in the branch %s", p, src.Branch)
	}
	defer f.Close()
	var b bytes.Buffer
	if _, err := io.Copy(&b, io.LimitReader(f, 2<<20)); err != nil {
		return res, err
	}
	res.Compose = b.String()
	return res, nil
}
