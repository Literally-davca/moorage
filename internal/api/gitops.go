package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/gitsync"
	"moorage/internal/host"
	"moorage/internal/lint"
	"moorage/internal/notify"
	"moorage/internal/store"
)

// ---- GitOps (M21G) and previews of Git branches (M21H) -----------------------------------
//
// A stack linked to a repository takes compose.yaml from a branch: every 5 minutes and on a
// webhook the hub clones the branch (shallow, in memory), lints the file and saves it as a
// new version with the commit in the history; then it deploys, or waits for Deploy when the
// stack is set to "prepare only". In Moorage the compose file is read-only (editor,
// assistant and MCP refuse); .env stays local. Errors keep the last good version running
// and send a "failed stack operation" alert. Detach from Git makes the file editable.
//
// Previews: with previews on, a push to another branch or an open pull request (webhook)
// creates <stack>-<branch> as a trial stack (limits, 72 h) with the main stack's .env and
// <branch>.<domain> when a service has a domain; closing the PR or deleting the branch
// removes it with its volumes.

const (
	gitEvery     = 5 * time.Minute
	previewHours = 72
)

var gitSyncMu sync.Map // host/stack → *sync.Mutex: one sync of a stack at a time

func gitLock(key string) *sync.Mutex {
	m, _ := gitSyncMu.LoadOrStore(key, &sync.Mutex{})
	return m.(*sync.Mutex)
}

// StartGitOps polls the linked stacks until ctx ends.
func (s *Server) StartGitOps(ctx context.Context) {
	go func() {
		t := time.NewTicker(gitEvery)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				links, _ := s.store.GitStacks(ctx)
				for _, g := range links {
					_ = s.syncGit(ctx, g.HostID, g.Stack, "poll")
				}
			}
		}
	}()
}

// gitLinked: compose of this stack comes from Git, so Moorage must not change it.
func (s *Server) gitLinked(ctx context.Context, hostID, stack string) (store.GitStack, bool) {
	if s.store == nil {
		return store.GitStack{}, false
	}
	g, ok, _ := s.store.GitStackOf(ctx, hostID, stack)
	return g, ok
}

// errGitReadOnly is the refusal for editor, assistant and MCP.
func errGitReadOnly(g store.GitStack) error {
	return engine.ValidationError{Msg: fmt.Sprintf("compose.yaml of this stack comes from Git (%s, branch %s): change it in the repository, or Detach from Git first. .env stays editable here.", g.URL, g.Branch)}
}

// syncGit fetches one link and applies a new commit. why: poll | webhook | link | manual.
func (s *Server) syncGit(ctx context.Context, hostID, stack, why string) error {
	mu := gitLock(hostID + "/" + stack)
	mu.Lock()
	defer mu.Unlock()
	g, ok, err := s.store.GitStackOf(ctx, hostID, stack)
	if err != nil || !ok {
		return err
	}
	h, _, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return err // offline host: the next poll tries again
	}
	fctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	res, err := gitsync.Fetch(fctx, gitsync.Source{URL: g.URL, Branch: g.Branch, Path: g.Path, Auth: g.Auth, Secret: g.Secret, HostKey: g.SSHHostKey})
	cancel()
	g.LastCheck = time.Now().UTC()
	if res.HostKey != "" && g.SSHHostKey == "" {
		g.SSHHostKey = res.HostKey
	}
	fail := func(msg string) error {
		first := g.LastError != msg
		g.LastError = msg
		_ = s.store.SaveGitStack(ctx, g)
		if first && why != "link" {
			s.log.Warn("git sync failed", "host", hostID, "stack", stack, "err", msg)
			s.notifyEvent(ctx, notify.EventDeployFailed, notify.Message{Status: "down", Event: notify.EventDeployFailed, HostID: hostID, Stack: stack,
				Title: "Git sync of " + stack + " failed", Text: msg + " The last good version keeps running.", URL: s.stackLink(hostID, stack)})
		}
		return errors.New(msg)
	}
	if err != nil {
		return fail(err.Error())
	}
	if res.Commit == g.LastCommit && g.LastError == "" {
		return s.store.SaveGitStack(ctx, g)
	}
	cur, getErr := h.GetStack(ctx, stack)
	exists := getErr == nil
	env := cur.Env
	compose := res.Compose
	if g.PreviewOf != "" {
		if compose, env, err = s.previewFiles(ctx, h, hostID, g, compose); err != nil {
			return fail(err.Error())
		}
	}
	for _, is := range lint.Lint(ctx, compose, env, lint.Options{Name: stack}) {
		if is.Severity == lint.Error || is.Severity == lint.DeployError {
			return fail(fmt.Sprintf("Commit %s isn't deployed: %s", short(res.Commit), is.Message))
		}
	}
	if !exists || compose != cur.Compose {
		if err := h.Save(ctx, stack, compose, env, "git", !exists); err != nil {
			return fail(err.Error())
		}
		if s.mon != nil {
			s.mon.StackEvent(hostID, stack, "edit", "git", fmt.Sprintf("Git %s: %s", short(res.Commit), res.Message))
		}
	}
	g.LastCommit, g.LastError = res.Commit, ""
	if g.AutoDeploy {
		op, err := h.RunAction(ctx, stack, "up", "git")
		if err != nil {
			return fail(err.Error())
		}
		s.watchOp(h, hostID, stack, "up", op.ID)
		g.PendingCommit = ""
	} else {
		g.PendingCommit = res.Commit
	}
	s.log.Info("git sync", "host", hostID, "stack", stack, "commit", short(res.Commit), "why", why, "deployed", g.AutoDeploy)
	return s.store.SaveGitStack(ctx, g)
}

func short(c string) string {
	if len(c) > 7 {
		return c[:7]
	}
	return c
}

// previewFiles turns the branch's compose into a preview: trial limits, the main stack's
// .env, and <branch>.<domain> for the services that have a domain there.
func (s *Server) previewFiles(ctx context.Context, h host.Host, hostID string, g store.GitStack, compose string) (string, string, error) {
	main, err := h.GetStack(ctx, g.PreviewOf)
	if err != nil {
		return "", "", fmt.Errorf("the main stack %s is gone: %w", g.PreviewOf, err)
	}
	if c, set := s.loadProxy(ctx, hostID); set {
		for svc, d := range composeDomains(main.Compose) {
			if out, _, err := editDomain(compose, g.Stack, svc, branchSlug(g.Branch)+"."+d, 0, c.style(), c.resolver(), c.network()); err == nil {
				compose = out
			}
		}
	}
	limited, err := lint.SetTrialLimits(lint.RemoveTrialLimits(compose), "1g", "1")
	if err != nil {
		return "", "", err
	}
	if _, found, _ := s.store.TrialOf(ctx, hostID, g.Stack); !found {
		now := time.Now().UTC()
		_ = s.store.SaveTrial(ctx, store.Trial{HostID: hostID, Stack: g.Stack, StartedAt: now, ExpiresAt: now.Add(previewHours * time.Hour),
			MemLimit: "1g", CPUs: "1", CreatedBy: "git"})
	}
	return limited, main.Env, nil
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func branchSlug(b string) string {
	s := strings.Trim(slugRe.ReplaceAllString(strings.ToLower(b), "-"), "-")
	if len(s) > 30 {
		s = strings.Trim(s[:30], "-")
	}
	if s == "" {
		s = "branch"
	}
	return s
}

func previewName(stack, branch string) string {
	n := stack + "-" + branchSlug(branch)
	if len(n) > 63 {
		n = strings.Trim(n[:63], "-")
	}
	return n
}

type gitLinkReq struct {
	URL        string `json:"url"`
	Branch     string `json:"branch"`
	Path       string `json:"path"`
	Auth       string `json:"auth"`
	Secret     string `json:"secret,omitempty"`
	AutoDeploy bool   `json:"autoDeploy"`
	Previews   bool   `json:"previews"`
}

type gitLinkDTO struct {
	Linked bool `json:"linked"`
	*store.GitStack
	WebhookURL string `json:"webhookUrl,omitempty"` // only right after it was made
}

func (s *Server) webhookURL(token string) string {
	base := strings.TrimRight(s.cfg.PublicURL, "/")
	if base == "" {
		base = "<Public URL>"
	}
	return base + "/api/webhooks/git/" + token
}

func newWebhookToken() (plain, hash string) { return generateRandomToken("mgw_") }

// getGitLink: GET /api/hosts/{host}/stacks/{name}/git
func (s *Server) getGitLink(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, false); !ok {
		return
	}
	g, ok, err := s.store.GitStackOf(r.Context(), r.PathValue("host"), r.PathValue("name"))
	if err != nil {
		s.engErr(w, err)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, gitLinkDTO{})
		return
	}
	if viewerReq(r) {
		// The stored secret and webhook hash never serialise; the URL may still
		// carry credentials or point at an internal git host.
		g.URL = maskCheckTarget(g.URL)
		g.LastError = maskViewerText(g.LastError, nil)
	}
	writeJSON(w, http.StatusOK, gitLinkDTO{Linked: true, GitStack: &g})
}

type gitInspectReq struct {
	URL       string `json:"url"`
	Branch    string `json:"branch"`
	Path      string `json:"path"`
	Auth      string `json:"auth"`
	Secret    string `json:"secret,omitempty"`
	StackName string `json:"stackName,omitempty"`
}

// inspectGit: POST /api/hosts/{host}/git/inspect (admin) – inspect a branch for compose or Dockerfile.
func (s *Server) inspectGit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, true); !ok {
		return
	}
	var req gitInspectReq
	if !readJSON(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Branch) == "" {
		req.Branch = "main"
	}
	if strings.TrimSpace(req.Auth) == "" {
		req.Auth = "none"
	}
	if (req.Auth == "token" || req.Auth == "ssh") && req.Secret == "" {
		writeErr(w, http.StatusBadRequest, "Give the access token or the deploy key.")
		return
	}
	src := gitsync.Source{URL: req.URL, Branch: req.Branch, Path: req.Path, Auth: req.Auth, Secret: req.Secret}
	res, err := gitsync.Inspect(r.Context(), src, req.StackName)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func normalizeGitLinkReq(req *gitLinkReq) {
	if req.Branch == "" {
		req.Branch = "main"
	}
	if req.Path == "" {
		req.Path = "compose.yaml"
	}
	if req.Auth == "" {
		req.Auth = "none"
	}
}

func (s *Server) applyGitLink(ctx context.Context, r *http.Request, hostID, name string, req gitLinkReq) (gitLinkDTO, int, string) {
	normalizeGitLinkReq(&req)
	prev, had := s.gitLinked(ctx, hostID, name)
	if req.Secret == "" && had && prev.Auth == req.Auth {
		req.Secret = prev.Secret // the secret is never sent back; empty keeps it
	}
	if (req.Auth == "token" || req.Auth == "ssh") && req.Secret == "" {
		return gitLinkDTO{}, http.StatusBadRequest, "Give the access token or the deploy key."
	}
	src := gitsync.Source{URL: req.URL, Branch: req.Branch, Path: req.Path, Auth: req.Auth, Secret: req.Secret}
	if err := gitsync.CheckSource(src); err != nil {
		return gitLinkDTO{}, http.StatusBadRequest, err.Error()
	}
	g := store.GitStack{
		HostID: hostID, Stack: name, URL: strings.TrimSpace(req.URL),
		Branch: req.Branch, Path: req.Path, Auth: req.Auth,
		Secret: req.Secret, AutoDeploy: req.AutoDeploy, Previews: req.Previews,
	}
	token := ""
	if had && prev.URL == g.URL {
		g.WebhookHash, g.SSHHostKey, g.LastCommit = prev.WebhookHash, prev.SSHHostKey, prev.LastCommit
	} else {
		token, g.WebhookHash = newWebhookToken()
	}
	if err := s.store.SaveGitStack(ctx, g); err != nil {
		return gitLinkDTO{}, http.StatusInternalServerError, err.Error()
	}
	if err := s.syncGit(ctx, hostID, name, "link"); err != nil {
		if !had {
			_ = s.store.DeleteGitStack(ctx, hostID, name) // a link that never worked isn't kept
		}
		return gitLinkDTO{}, http.StatusBadRequest, err.Error()
	}
	g, _, _ = s.store.GitStackOf(ctx, hostID, name)
	setAuditStack(r, name)
	s.stackEvent(r, name, "edit", "Linked to Git: "+g.URL+" ("+g.Branch+")")
	out := gitLinkDTO{Linked: true, GitStack: &g}
	if token != "" {
		out.WebhookURL = s.webhookURL(token)
	}
	return out, http.StatusOK, ""
}

// putGitLink: PUT /api/hosts/{host}/stacks/{name}/git (admin) – link or change the link.
// The first sync runs right away, so a wrong URL, token or path shows at once.
func (s *Server) putGitLink(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req gitLinkReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	st, err := h.GetStack(ctx, name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if !st.Managed || st.Self {
		writeErr(w, http.StatusConflict, "Only stacks Moorage manages can follow Git (not Moorage's own).")
		return
	}
	out, code, errMsg := s.applyGitLink(ctx, r, hostID, name, req)
	if errMsg != "" {
		if code >= 500 {
			s.engErr(w, errors.New(errMsg))
		} else {
			writeErr(w, code, errMsg)
		}
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// gitAction: POST /api/hosts/{host}/stacks/{name}/git/{action} (admin): sync | deploy |
// webhook (a new webhook URL; the old one stops working).
func (s *Server) gitAction(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx, hostID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	g, linked := s.gitLinked(ctx, hostID, name)
	if !linked {
		writeErr(w, http.StatusNotFound, "This stack isn't linked to Git.")
		return
	}
	setAuditStack(r, name)
	switch r.PathValue("action") {
	case "sync":
		if err := s.syncGit(ctx, hostID, name, "manual"); err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
	case "deploy":
		op, err := h.RunAction(ctx, name, "up", currentUser(r).Username)
		if err != nil {
			s.engErr(w, err)
			return
		}
		s.watchOp(h, hostID, name, "up", op.ID)
		g.PendingCommit = ""
		_ = s.store.SaveGitStack(ctx, g)
		writeJSON(w, http.StatusOK, map[string]any{"op": op})
		return
	case "webhook":
		token, hash := newWebhookToken()
		g.WebhookHash = hash
		if err := s.store.SaveGitStack(ctx, g); err != nil {
			s.engErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"webhookUrl": s.webhookURL(token)})
		return
	default:
		writeErr(w, http.StatusNotFound, "Unknown action.")
		return
	}
	g, _, _ = s.store.GitStackOf(ctx, hostID, name)
	writeJSON(w, http.StatusOK, gitLinkDTO{Linked: true, GitStack: &g})
}

// detachGit: DELETE /api/hosts/{host}/stacks/{name}/git (admin) – compose becomes
// editable again; the files stay as they are.
func (s *Server) detachGit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, true); !ok {
		return
	}
	ctx, hostID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	if err := s.store.DeleteGitStack(ctx, hostID, name); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditStack(r, name)
	s.stackEvent(r, name, "edit", "Detached from Git")
	w.WriteHeader(http.StatusNoContent)
}

// gitWebhookEvent is the part of a GitHub, Gitea, Forgejo or GitLab payload Moorage reads.
type gitWebhookEvent struct {
	Ref         string `json:"ref"`
	After       string `json:"after"`
	Deleted     bool   `json:"deleted"`
	Action      string `json:"action"`
	PullRequest *struct {
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	} `json:"pull_request"`
	ObjectAttributes *struct { // GitLab merge request
		SourceBranch string `json:"source_branch"`
		Action       string `json:"action"`
		State        string `json:"state"`
	} `json:"object_attributes"`
}

// branchEvent reads which branch the event is about and whether it went away.
func (e gitWebhookEvent) branchEvent() (branch string, gone bool) {
	switch {
	case e.PullRequest != nil:
		return e.PullRequest.Head.Ref, e.Action == "closed"
	case e.ObjectAttributes != nil && e.ObjectAttributes.SourceBranch != "":
		return e.ObjectAttributes.SourceBranch, e.ObjectAttributes.Action == "close" || e.ObjectAttributes.Action == "merge" ||
			e.ObjectAttributes.State == "closed" || e.ObjectAttributes.State == "merged"
	case strings.HasPrefix(e.Ref, "refs/heads/"):
		return strings.TrimPrefix(e.Ref, "refs/heads/"), e.Deleted || strings.Trim(e.After, "0") == "" && e.After != ""
	}
	return "", false
}

// handleGitWebhook: POST /api/webhooks/git/{token} – public; the token is the secret.
// The work runs in the background (a forge waits only a few seconds).
func (s *Server) handleGitWebhook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if !whIPRate.allow(clientIP(r), 30) {
		writeErr(w, http.StatusTooManyRequests, "Too many requests.")
		return
	}
	sum := sha256.Sum256([]byte(r.PathValue("token")))
	g, ok, err := s.store.GitStackByWebhook(r.Context(), hex.EncodeToString(sum[:]))
	if err != nil || !ok {
		writeErr(w, http.StatusNotFound, "Unknown webhook.")
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var ev gitWebhookEvent
	_ = json.Unmarshal(body, &ev)
	branch, gone := ev.branchEvent()
	key := g.HostID + "/" + g.Stack + "/" + branch
	switch {
	case branch == "" || branch == g.Branch:
		whDebouncer.schedule(key, 3*time.Second, func() { _ = s.syncGit(context.Background(), g.HostID, g.Stack, "webhook") })
	case g.Previews:
		whDebouncer.schedule(key, 3*time.Second, func() { s.previewEvent(context.Background(), g, branch, gone) })
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued"})
}

// previewEvent creates, updates or removes the preview of a branch (M21H).
func (s *Server) previewEvent(ctx context.Context, main store.GitStack, branch string, gone bool) {
	name := previewName(main.Stack, branch)
	if gone {
		h, _, err := s.reg.Get(ctx, main.HostID)
		if err != nil {
			return
		}
		if _, linked, _ := s.store.GitStackOf(ctx, main.HostID, name); !linked {
			return // not a preview Moorage made: leave it alone
		}
		if err := runAndWait(ctx, h, name, "down-volumes", "git"); err != nil {
			s.log.Warn("preview remove: down failed", "stack", name, "err", err)
			return
		}
		_ = h.Delete(ctx, name, "git")
		_ = s.store.DeleteGitStack(ctx, main.HostID, name)
		_ = s.store.DeleteTrial(ctx, main.HostID, name)
		_ = s.store.DeleteStackMetrics(ctx, main.HostID, name)
		s.log.Info("preview removed", "host", main.HostID, "stack", name, "branch", branch)
		return
	}
	if _, linked, _ := s.store.GitStackOf(ctx, main.HostID, name); !linked {
		h, _, err := s.reg.Get(ctx, main.HostID)
		if err != nil {
			return
		}
		if _, err := h.GetStack(ctx, name); err == nil {
			s.log.Warn("preview skipped: a stack of that name exists", "stack", name)
			return
		}
		p := main
		p.Stack, p.Branch, p.PreviewOf, p.Previews, p.AutoDeploy, p.WebhookHash, p.LastCommit, p.PendingCommit, p.LastError =
			name, branch, main.Stack, false, true, "", "", "", ""
		if err := s.store.SaveGitStack(ctx, p); err != nil {
			return
		}
	}
	_ = s.syncGit(ctx, main.HostID, name, "webhook")
}
