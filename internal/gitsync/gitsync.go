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
	"sort"
	"strings"

	"github.com/go-git/go-billy/v5"
	"github.com/go-git/go-billy/v5/memfs"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
	gitssh "github.com/go-git/go-git/v5/plumbing/transport/ssh"
	"github.com/go-git/go-git/v5/storage/memory"
	xssh "golang.org/x/crypto/ssh"

	"moorage/internal/engine"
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

// InspectResult describes what a Git repository branch contains for creating a new stack.
type InspectResult struct {
	Commit           string `json:"commit"`
	Message          string `json:"message"`
	HasCompose       bool   `json:"hasCompose"`
	ComposePath      string `json:"composePath,omitempty"`
	Compose          string `json:"compose,omitempty"`
	HasDockerfile    bool   `json:"hasDockerfile"`
	DockerfilePath   string `json:"dockerfilePath,omitempty"`
	SuggestedCompose string `json:"suggestedCompose,omitempty"`
	HostKey          string `json:"hostKey,omitempty"`
	// Candidates lists the compose files and Dockerfiles found in the branch (compose first,
	// shallow first), capped at maxCandidates; CandidatesTotal is how many there were.
	Candidates      []Candidate `json:"candidates,omitempty"`
	CandidatesTotal int         `json:"candidatesTotal,omitempty"`
}

// Candidate is one file the user can pick: Kind is "compose" or "dockerfile".
type Candidate struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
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
	repo, commit, msg, hostKey, err := cloneBranch(ctx, src)
	if err != nil {
		return Result{}, err
	}
	res := Result{Commit: commit, Message: msg, HostKey: hostKey}
	wt, err := repo.Worktree()
	if err != nil {
		return res, err
	}
	compose, err := readRepoText(wt, p, 2<<20)
	if err != nil {
		return res, fmt.Errorf("%s isn't in the branch %s", p, src.Branch)
	}
	res.Compose = compose
	return res, nil
}

// Inspect clones the branch (depth 1, in memory) and looks for a compose file,
// falling back to a Dockerfile (yielding a compose with `build: <url>#<branch>[:<subdir>]`).
func Inspect(ctx context.Context, src Source, stackName string) (InspectResult, error) {
	if src.Branch == "" {
		src.Branch = "main"
	}
	if err := CheckSource(src); err != nil {
		return InspectResult{}, err
	}
	repo, commit, msg, hostKey, err := cloneBranch(ctx, src)
	if err != nil {
		return InspectResult{}, err
	}
	res := InspectResult{Commit: commit, Message: msg, HostKey: hostKey}
	wt, err := repo.Worktree()
	if err != nil {
		return res, err
	}
	res.Candidates, res.CandidatesTotal = findCandidates(wt.Filesystem)
	composeCandidates := []string{"compose.yaml", "compose.yml", "docker-compose.yml", "docker-compose.yaml"}
	if strings.TrimSpace(src.Path) != "" {
		p, _ := cleanPath(src.Path)
		if !isDockerfileName(path.Base(p)) {
			if content, err := readRepoText(wt, p, 2<<20); err == nil {
				res.HasCompose = true
				res.ComposePath = p
				res.Compose = content
				return res, nil
			}
		}
		dfCandidates := []string{}
		if isDockerfileName(path.Base(p)) {
			dfCandidates = append(dfCandidates, p)
		} else {
			if fi, err := wt.Filesystem.Stat(p); err == nil && fi.IsDir() {
				dfCandidates = append(dfCandidates, path.Join(p, "Dockerfile"))
			}
			dir := path.Dir(p)
			if dir != "." {
				dfCandidates = append(dfCandidates, path.Join(dir, "Dockerfile"))
			}
			dfCandidates = append(dfCandidates, "Dockerfile")
		}
		for _, dfPath := range dfCandidates {
			if dfContent, err := readRepoText(wt, dfPath, engine.MaxStackFile); err == nil {
				res.HasDockerfile = true
				res.DockerfilePath = dfPath
				res.SuggestedCompose = engine.SuggestComposeFromDockerfileContext(stackName, buildContextURL(src.URL, src.Branch, path.Dir(dfPath)), dfContent)
				return res, nil
			}
		}
		return res, fmt.Errorf("%s (or a Dockerfile) isn't in the branch %s", p, src.Branch)
	}
	for _, cand := range composeCandidates {
		if content, err := readRepoText(wt, cand, 2<<20); err == nil {
			res.HasCompose = true
			res.ComposePath = cand
			res.Compose = content
			return res, nil
		}
	}
	for _, dfPath := range []string{"Dockerfile", "dockerfile"} {
		if dfContent, err := readRepoText(wt, dfPath, engine.MaxStackFile); err == nil {
			res.HasDockerfile = true
			res.DockerfilePath = dfPath
			res.SuggestedCompose = engine.SuggestComposeFromDockerfileContext(stackName, buildContextURL(src.URL, src.Branch, ""), dfContent)
			return res, nil
		}
	}
	return res, fmt.Errorf("no compose file or Dockerfile found in branch %s", src.Branch)
}

const (
	maxCandidates     = 100
	maxCandidateDepth = 5
	maxWalkEntries    = 5000 // keeps a huge repository from costing a Pi much time or memory
)

var skipDirs = map[string]bool{".git": true, "node_modules": true, "vendor": true, "dist": true, "build": true}

func isDockerfileName(name string) bool {
	n := strings.ToLower(name)
	return n == "dockerfile" || strings.HasPrefix(n, "dockerfile.") || strings.HasSuffix(n, ".dockerfile")
}

func isComposeName(name string) bool {
	n := strings.ToLower(name)
	if !strings.HasSuffix(n, ".yaml") && !strings.HasSuffix(n, ".yml") {
		return false
	}
	return strings.HasPrefix(n, "compose.") || strings.HasPrefix(n, "docker-compose.")
}

// findCandidates walks the in-memory clone for compose files and Dockerfiles. Compose files
// come first, then Dockerfiles; within a kind the shallower path first.
func findCandidates(fs billy.Filesystem) ([]Candidate, int) {
	var found []Candidate
	visited := 0
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		entries, err := fs.ReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if visited++; visited > maxWalkEntries {
				return
			}
			p := path.Join(dir, e.Name())
			if e.IsDir() {
				if depth < maxCandidateDepth && !skipDirs[e.Name()] {
					walk(p, depth+1)
				}
				continue
			}
			p = strings.TrimPrefix(p, "/")
			switch {
			case isComposeName(e.Name()):
				found = append(found, Candidate{Path: p, Kind: "compose"})
			case isDockerfileName(e.Name()):
				found = append(found, Candidate{Path: p, Kind: "dockerfile"})
			}
		}
	}
	walk("", 0)
	rank := func(c Candidate) int {
		if c.Kind == "compose" {
			return 0
		}
		return 1
	}
	sort.Slice(found, func(i, j int) bool {
		a, b := found[i], found[j]
		if rank(a) != rank(b) {
			return rank(a) < rank(b)
		}
		da, db := strings.Count(a.Path, "/"), strings.Count(b.Path, "/")
		if da != db {
			return da < db
		}
		return a.Path < b.Path
	})
	total := len(found)
	if total > maxCandidates {
		found = found[:maxCandidates]
	}
	return found, total
}

func buildContextURL(rawURL, branch, subdir string) string {
	ctx := strings.TrimSpace(rawURL) + "#" + branch
	subdir = strings.Trim(subdir, "./")
	if subdir != "" {
		ctx += ":" + subdir
	}
	return ctx
}

func cloneBranch(ctx context.Context, src Source) (repo *git.Repository, commit, msg, hostKey string, err error) {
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
		keys, keyErr := gitssh.NewPublicKeys("git", []byte(src.Secret), "")
		if keyErr != nil {
			return nil, "", "", "", fmt.Errorf("the deploy key can't be read: %w", keyErr)
		}
		keys.HostKeyCallback = func(_ string, _ net.Addr, key xssh.PublicKey) error {
			seen := base64.StdEncoding.EncodeToString(key.Marshal())
			if src.HostKey != "" && src.HostKey != seen {
				return errors.New("the server's SSH host key changed since the link was made – check the server, then link the stack again")
			}
			hostKey = seen
			return nil
		}
		opts.Auth = keys
	}
	repo, err = git.CloneContext(ctx, memory.NewStorage(), memfs.New(), opts)
	if err != nil {
		var nre git.NoMatchingRefSpecError
		if errors.As(err, &nre) || errors.Is(err, plumbing.ErrReferenceNotFound) || strings.Contains(err.Error(), "couldn't find remote ref") {
			return nil, "", "", "", ErrBranchGone
		}
		if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) {
			return nil, "", "", "", errors.New("the repository refused access – check the token or deploy key")
		}
		return nil, "", "", "", err
	}
	head, err := repo.Head()
	if err != nil {
		return nil, "", "", "", err
	}
	c, err := repo.CommitObject(head.Hash())
	if err != nil {
		return nil, "", "", "", err
	}
	return repo, head.Hash().String(), strings.TrimSpace(strings.SplitN(c.Message, "\n", 2)[0]), hostKey, nil
}

func readRepoText(wt *git.Worktree, p string, limit int64) (string, error) {
	fi, err := wt.Filesystem.Stat(p)
	if err != nil || fi.IsDir() {
		return "", errors.New("not a file")
	}
	f, err := wt.Filesystem.Open(p)
	if err != nil {
		return "", err
	}
	defer f.Close()
	var b bytes.Buffer
	if _, err := io.Copy(&b, io.LimitReader(f, limit)); err != nil {
		return "", err
	}
	return b.String(), nil
}
