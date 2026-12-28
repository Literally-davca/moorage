package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/gitsync"
	"moorage/internal/host"
	"moorage/internal/lint"
	"moorage/internal/stacksnap"
	"moorage/internal/store"
)

// ---- move a stack to another host (M21K) ---------------------------------------------
//
// Move to host: checks the target (writable, no stack of that name, free ports, room for
// the data), stops the stack, takes a snapshot (volumes and bind mounts in the stack
// folder), streams it through the hub to the target, saves the files there, restores the
// data and starts it. Checks, links, the Git link and the history of resources follow the
// stack. The old stack is only stopped – deleting it is the user's step, so a move can be
// undone. Bind mounts outside the stack folder (e.g. /mnt/media) aren't moved: the check
// lists them and the move needs a confirmation. The whole stack moves (its services share
// networks, depends_on and volumes).

type moveCheck struct {
	Problems []string     `json:"problems"` // the move can't start
	Warnings []string     `json:"warnings"`
	Outside  []string     `json:"outside"`         // bind mounts that stay behind
	Bytes    int64        `json:"bytes"`           // data to move (estimate, uncompressed)
	Split    *splitResult `json:"split,omitempty"` // service move only
	Arch     []string     `json:"arch,omitempty"`  // images without a build for the target's CPU
	// Git is set for a service move out of a Git-linked stack: the compose change goes to
	// a new branch there, which needs a write token.
	Git *moveGit `json:"git,omitempty"`
}

type moveGit struct {
	Branch string `json:"branch"` // the branch the stack follows; never written to
	source gitsync.Source
}

type moveStatus struct {
	Target   string    `json:"target"`
	Name     string    `json:"name"`               // the stack on the target
	Services []string  `json:"services,omitempty"` // service move only
	Branch   string    `json:"branch,omitempty"`   // Git-linked service move: the pushed branch
	Step     string    `json:"step"`
	Done     bool      `json:"done"`
	Error    string    `json:"error,omitempty"`
	At       time.Time `json:"at"`
}

var moves sync.Map // source host/stack → *moveStatus

type moveReq struct {
	Target        string `json:"target"`
	Confirm       bool   `json:"confirm"`
	AcceptOutside bool   `json:"acceptOutside"`
	AcceptArch    bool   `json:"acceptArch"` // "Move anyway"
	GitToken      string `json:"gitToken"`   // used once, never stored
	// service move: only these services (coupled ones are added) become a new stack
	Services   []string `json:"services"`
	TargetName string   `json:"targetName"`
}

func (s *Server) checkMove(ctx context.Context, src host.Host, srcID, name string, req *moveReq) (moveCheck, host.Host, engine.Stack) {
	targetID := req.Target
	c := moveCheck{Problems: []string{}, Warnings: []string{}, Outside: []string{}}
	st, err := src.GetStack(ctx, name)
	if err != nil {
		c.Problems = append(c.Problems, err.Error())
		return c, nil, st
	}
	if !st.Managed || st.Self {
		c.Problems = append(c.Problems, "Only stacks Moorage manages can move (not Moorage's own).")
		return c, nil, st
	}
	if targetID == srcID {
		c.Problems = append(c.Problems, "Pick another host.")
		return c, nil, st
	}
	th, te, err := s.reg.Get(ctx, targetID)
	if err != nil {
		c.Problems = append(c.Problems, "The target host isn't connected.")
		return c, nil, st
	}
	if te.ReadOnly {
		c.Problems = append(c.Problems, te.Name+" is read-only.")
	}
	newName, compose, env := name, st.Compose, st.Env
	part := map[string]bool{}
	if len(req.Services) > 0 {
		split, err := splitStack(ctx, name, st.Compose, st.Env, req.Services)
		if err != nil {
			c.Problems = append(c.Problems, "Can't split the stack: "+err.Error()+".")
			return c, nil, st
		}
		c.Problems = append(c.Problems, split.Blockers...)
		c.Warnings = append(c.Warnings, split.Warnings...)
		if link, git, _ := s.store.GitStackOf(ctx, srcID, name); git {
			if gitsync.CheckPushURL(link.URL) != nil {
				c.Problems = append(c.Problems, "This stack's Git repository isn't an https:// address: Moorage pushes only with a token over https. Change the services in Git, or unlink the stack first.")
			} else {
				c.Git = &moveGit{Branch: link.Branch, source: gitsync.Source{URL: link.URL, Branch: link.Branch, Path: link.Path}}
				c.Warnings = append(c.Warnings, "The new compose.yaml goes to a new branch; open the pull request yourself. Until you merge it, a deploy from "+link.Branch+" starts the moved services here again.")
			}
		}
		for _, n := range split.Services {
			part[n] = true
		}
		if req.TargetName == "" {
			req.TargetName = name + "-" + req.Services[0]
		}
		if !stackNameRe.MatchString(req.TargetName) {
			c.Problems = append(c.Problems, "Use lower-case letters, digits, - and _ for the new stack's name.")
		}
		newName, compose, env = req.TargetName, split.Compose, split.Env
		for i, hint := range split.Hints {
			where := srcID
			if part[hint.To] {
				where = targetID
			}
			if split.Hints[i].Address = s.vpnAddress(ctx, where); split.Hints[i].Address == "" {
				split.Hints[i].Address, _ = s.hostLinkAddresses(ctx, where)
			}
		}
		c.Split = &split
	}
	if _, err := th.GetStack(ctx, newName); err == nil {
		c.Problems = append(c.Problems, te.Name+" already has a stack called "+newName+".")
	}
	if _, ok := src.(host.Snapshotter); !ok {
		c.Problems = append(c.Problems, "This host can't take snapshots (update its agent).")
	}
	if _, ok := th.(host.Snapshotter); !ok {
		c.Problems = append(c.Problems, te.Name+" can't take snapshots (update its agent).")
	}
	if !th.Info(ctx).RestoreCreates {
		c.Problems = append(c.Problems, te.Name+" runs an older Moorage that would not restore the data (update its agent).")
	}
	if len(part) > 0 && !src.Info(ctx).RestoreCreates {
		c.Problems = append(c.Problems, "This host runs an older Moorage that can't move a single service (update its agent).")
	}
	for _, is := range lint.Lint(ctx, compose, env, lint.Options{Name: newName, Running: s.runningPorts(ctx, targetID, th, "")}) {
		if is.Code == "port-taken" {
			c.Problems = append(c.Problems, "On "+te.Name+": "+is.Message)
		}
	}
	if sn, ok := src.(host.Snapshotter); ok {
		if plan, err := sn.SnapshotPlan(ctx, name, ""); err == nil {
			if len(part) == 0 {
				c.Bytes = plan.Estimate
			}
			for _, p := range plan.Sources {
				if len(part) > 0 {
					// anonymous and inherited volumes show up only here
					for _, u := range p.Users {
						if !p.External && part[u] != part[p.Service] {
							c.Problems = append(c.Problems, fmt.Sprintf("%s and %s share %s.", p.Service, u, p.Source))
						}
					}
					if !part[p.Service] {
						continue
					}
					if !p.External && p.Size > 0 {
						c.Bytes += p.Size
					}
				}
				if p.External {
					c.Outside = append(c.Outside, p.Source+" ("+p.Service+")")
				}
			}
		}
	}
	if res := th.Info(ctx).Resources; res != nil && c.Bytes > 0 {
		var free int64
		for _, d := range res.Disks {
			free = max(free, d.Free)
		}
		// the snapshot file and the restored data both need room on the target
		if free > 0 && free < 2*c.Bytes {
			c.Problems = append(c.Problems, fmt.Sprintf("%s has %s free, the move needs about %s.", te.Name, fmtBytes(free), fmtBytes(2*c.Bytes)))
		}
	}
	switch {
	case len(part) > 0:
		c.Warnings = append(c.Warnings, "Only the moved services stop; the rest of the stack keeps running. compose.yaml here stays unchanged until you remove them.")
	case len(st.Containers) > 0:
		c.Warnings = append(c.Warnings, "The stack stops for the move and stays stopped on this host.")
	}
	if len(c.Problems) == 0 {
		wrong, unread := checkArchs(ctx, newName, compose, env, th.Info(ctx).Arch, engine.ImageArchs)
		c.Arch = wrong
		if len(unread) > 0 {
			c.Warnings = append(c.Warnings, "Couldn't check whether these have a build for "+te.Name+"'s CPU: "+strings.Join(unread, ", ")+".")
		}
	}
	return c, th, st
}

// checkArchs asks the registry about every image that will be pulled on the target.
// wrong has no build for arch; unread couldn't be asked (private, offline, unknown arch).
func checkArchs(ctx context.Context, stack, compose, env, arch string, archs func(context.Context, string, *http.Client) ([]string, error)) (wrong, unread []string) {
	project, err := engine.LoadProject(ctx, stack, "", compose, env)
	if err != nil {
		return nil, nil // the target reports a broken compose file itself
	}
	var images []string
	for _, svc := range project.Services {
		if svc.Build == nil && svc.Image != "" {
			images = append(images, svc.Image)
		}
	}
	slices.Sort(images)
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for _, ref := range slices.Compact(images) {
		have, err := []string(nil), error(nil)
		if arch != "" {
			have, err = archs(ctx, ref, nil)
		}
		switch {
		case arch == "" || err != nil:
			unread = append(unread, ref)
		case !slices.Contains(have, arch):
			wrong = append(wrong, ref+" (has "+strings.Join(have, ", ")+", the target is "+arch+")")
		}
	}
	return wrong, unread
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d kB", n>>10)
}

// moveStack: POST /api/hosts/{host}/stacks/{name}/move (admin). Without confirm it only
// checks; with confirm the move runs in the background (GET … /move shows the step).
func (s *Server) moveStack(w http.ResponseWriter, r *http.Request) {
	src, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req moveReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, srcID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	check, th, st := s.checkMove(ctx, src, srcID, name, &req)
	if !req.Confirm || len(check.Problems) > 0 {
		writeJSON(w, http.StatusOK, check)
		return
	}
	if len(check.Outside) > 0 && !req.AcceptOutside {
		writeErr(w, http.StatusPreconditionRequired, "Some bind mounts stay on this host: confirm to move without them.")
		return
	}
	if len(check.Arch) > 0 && !req.AcceptArch {
		writeErr(w, http.StatusPreconditionRequired, "Some images have no build for the target's CPU: choose Move anyway to move regardless.")
		return
	}
	branch := ""
	if check.Git != nil {
		if strings.TrimSpace(req.GitToken) == "" {
			writeErr(w, http.StatusPreconditionRequired, "Give a token that may write to the repository.")
			return
		}
		// before anything stops: if the push is refused, nothing has changed
		branch = "moorage/move-" + name + "-" + time.Now().UTC().Format("20060102-150405")
		msg := "Move " + strings.Join(check.Split.Services, ", ") + " out of " + name
		pctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if err := gitsync.PushBranch(pctx, check.Git.source, strings.TrimSpace(req.GitToken), branch, st.Compose, check.Split.Source, msg); err != nil {
			writeErr(w, http.StatusBadGateway, "Nothing was changed: "+err.Error()+".")
			return
		}
	}
	key := srcID + "/" + name
	status := &moveStatus{Target: req.Target, Name: name, Step: "Stopping the stack", At: time.Now()}
	if check.Split != nil {
		status.Name, status.Services, status.Step, status.Branch = req.TargetName, check.Split.Services, "Taking a snapshot", branch
	}
	if _, busy := moves.LoadOrStore(key, status); busy {
		if cur, _ := moves.Load(key); cur != nil && !cur.(*moveStatus).Done {
			writeErr(w, http.StatusConflict, "This stack is already moving.")
			return
		}
		moves.Store(key, status)
	}
	user := currentUser(r).Username
	setAuditStack(r, name)
	if check.Split != nil {
		s.stackEvent(r, name, "edit", "Moving "+strings.Join(status.Services, ", ")+" to host "+req.Target)
		go s.runMove(src, th, srcID, req.Target, name, st, user, status, check.Split)
	} else {
		s.stackEvent(r, name, "edit", "Moving to host "+req.Target)
		go s.runMove(src, th, srcID, req.Target, name, st, user, status, nil)
	}
	writeJSON(w, http.StatusAccepted, status)
}

// moveState: GET /api/hosts/{host}/stacks/{name}/move – the running or last move, and
// the services a service move can pick from.
func (s *Server) moveState(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	out := struct {
		Status   any      `json:"status"`
		Services []string `json:"services"`
	}{Services: []string{}}
	if v, ok := moves.Load(r.PathValue("host") + "/" + r.PathValue("name")); ok {
		if viewerReq(r) {
			if st, isStatus := v.(*moveStatus); isStatus {
				cp := *st
				cp.Error = maskViewerText(cp.Error, nil)
				out.Status = &cp
			} else {
				out.Status = v
			}
		} else {
			out.Status = v
		}
	}
	if st, err := h.GetStack(r.Context(), r.PathValue("name")); err == nil && st.Managed && !st.Self {
		out.Services = stackServices(r.Context(), st.Name, st.Compose, st.Env)
	}
	writeJSON(w, http.StatusOK, out)
}

// moveCleanup: POST /api/hosts/{host}/stacks/{name}/move/cleanup (admin). The second step
// of a service move: take the services out of the source compose.yaml and remove their
// containers. Volumes and folders stay on this host.
func (s *Server) moveCleanup(w http.ResponseWriter, r *http.Request) {
	src, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req moveReq
	if !readJSON(w, r, &req) {
		return
	}
	ctx, srcID, name := r.Context(), r.PathValue("host"), r.PathValue("name")
	if v, busy := moves.Load(srcID + "/" + name); busy && !v.(*moveStatus).Done {
		writeErr(w, http.StatusConflict, "This stack is still moving.")
		return
	}
	st, err := src.GetStack(ctx, name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if _, git, _ := s.store.GitStackOf(ctx, srcID, name); git {
		writeErr(w, http.StatusConflict, "This stack follows Git: merge the pushed branch and sync, that removes the services here.")
		return
	}
	split, err := splitStack(ctx, name, st.Compose, st.Env, req.Services)
	if err != nil {
		writeErr(w, http.StatusConflict, "Nothing to remove: "+err.Error()+".")
		return
	}
	if len(split.Blockers) > 0 {
		writeErr(w, http.StatusConflict, split.Blockers[0])
		return
	}
	// only what really runs elsewhere now
	th, _, err := s.reg.Get(ctx, req.Target)
	if err != nil {
		writeErr(w, http.StatusConflict, "The target host isn't connected.")
		return
	}
	moved, err := th.GetStack(ctx, req.TargetName)
	if err != nil || req.Target == srcID {
		writeErr(w, http.StatusConflict, "The new stack isn't on the target: move the services first.")
		return
	}
	there := stackServices(ctx, moved.Name, moved.Compose, moved.Env)
	for _, n := range split.Services {
		if !slices.Contains(there, n) {
			writeErr(w, http.StatusConflict, req.TargetName+" has no service "+n+": move it first.")
			return
		}
	}
	user := currentUser(r).Username
	if err := src.Save(ctx, name, split.Source, st.Env, user, false); err != nil {
		s.engErr(w, err)
		return
	}
	setAuditStack(r, name)
	s.stackEvent(r, name, "edit", "Removed "+strings.Join(split.Services, ", ")+" (moved to host "+req.Target+")")
	if err := runAndWait(ctx, src, name, "up-prune", user); err != nil {
		writeErr(w, http.StatusBadGateway, "compose.yaml is updated, but starting the rest failed: "+err.Error())
		return
	}
	moves.Delete(srcID + "/" + name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runMove(src, dst host.Host, srcID, dstID, name string, st engine.Stack, user string, status *moveStatus, split *splitResult) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()
	step := func(msg string) { status.Step, status.At = msg, time.Now() }
	fail := func(err error) {
		status.Error, status.Done = err.Error(), true
		s.log.Warn("stack move failed", "stack", name, "from", srcID, "to", dstID, "step", status.Step, "err", err)
	}
	srcSn, dstSn := src.(host.Snapshotter), dst.(host.Snapshotter)

	newName, compose, env, note := name, st.Compose, st.Env, "Move to "+dstID
	req := engine.SnapshotRequest{Mode: "stop", Kind: "manual", Author: user}
	if split != nil {
		newName, compose, env = status.Name, split.Compose, split.Env
		note, req.Move = "Move of "+strings.Join(split.Services, ", ")+" to "+dstID, split.Services
	}
	req.Note = note
	if split == nil && len(st.Containers) > 0 {
		if err := runAndWait(ctx, src, name, "stop", user); err != nil {
			fail(err)
			return
		}
	}
	step("Taking a snapshot")
	op, err := srcSn.CreateSnapshot(ctx, name, req)
	if err == nil {
		err = waitOp(ctx, src, op.ID)
	}
	if err != nil {
		fail(fmt.Errorf("snapshot: %w", err))
		return
	}
	list, err := srcSn.ListSnapshots(ctx, name)
	if err != nil || len(list) == 0 {
		fail(errors.New("the snapshot isn't there"))
		return
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Time.After(list[j].Time) })
	i := slices.IndexFunc(list, func(m stacksnap.Manifest) bool { return m.Note == note })
	if i < 0 {
		fail(errors.New("the snapshot isn't there"))
		return
	}
	snap := list[i]

	step("Saving the files on the target")
	if err := dst.Save(ctx, newName, compose, env, user, true); err != nil {
		fail(err)
		return
	}
	step("Copying the data")
	pr, pw := io.Pipe()
	go func() {
		_, err := srcSn.DownloadSnapshot(ctx, name, snap.ID, pw)
		pw.CloseWithError(err)
	}()
	m, err := dstSn.ImportSnapshot(ctx, newName, pr)
	pr.Close()
	if err != nil {
		fail(fmt.Errorf("copy: %w", err))
		return
	}
	step("Restoring the data")
	op, err = dstSn.RestoreSnapshot(ctx, newName, m.ID, engine.RestoreRequest{Scope: "data", Author: user})
	if err == nil {
		err = waitOp(ctx, dst, op.ID)
	}
	if err != nil {
		fail(fmt.Errorf("restore: %w", err))
		return
	}
	step("Starting on the target")
	if err := runAndWait(ctx, dst, newName, "up", user); err != nil {
		fail(err)
		return
	}
	if split != nil {
		// the two stacks need each other across hosts: alerts group by it
		from, to := store.StackRef{HostID: srcID, Stack: name}, store.StackRef{HostID: dstID, Stack: newName}
		var errs []error
		if split.RestNeedsMoved {
			_, err := s.store.AddManualDep(ctx, from, to, user)
			errs = append(errs, err)
		}
		if split.MovedNeedsRest {
			_, err := s.store.AddManualDep(ctx, to, from, user)
			errs = append(errs, err)
		}
		if err := errors.Join(errs...); err != nil {
			s.log.Warn("record cross-host dependency", "err", err)
		}
		s.reloadDeps(ctx)
		status.Step, status.Done = "Moved. Check the new stack, then remove the services from this one.", true
		s.log.Info("services moved", "stack", name, "services", split.Services, "from", srcID, "to", dstID, "user", user)
		return
	}
	step("Moving checks and links")
	s.moveRecords(ctx, srcID, dstID, name)
	status.Step, status.Done = "Moved. The old stack is stopped on its host; delete it when the new one works.", true
	s.log.Info("stack moved", "stack", name, "from", srcID, "to", dstID, "user", user)
}

// waitOp follows an operation to its end.
func waitOp(ctx context.Context, h host.Host, id string) error {
	if id == "" {
		return nil
	}
	var opErr string
	if err := h.FollowOp(ctx, id, func(ev host.OpEvent) error {
		if ev.Done {
			opErr = ev.Error
		}
		return nil
	}); err != nil {
		return err
	}
	if opErr != "" {
		return errors.New(opErr)
	}
	return nil
}

// moveRecords points checks, links, the Git link and the trial at the new host.
func (s *Server) moveRecords(ctx context.Context, srcID, dstID, name string) {
	if checks, err := s.store.Checks(ctx); err == nil {
		for _, c := range checks {
			if c.HostID == srcID && c.Stack == name {
				c.HostID = dstID
				_, _ = s.store.SaveCheck(ctx, c)
			}
		}
	}
	src, dst := s.manualLinks(ctx, srcID), s.manualLinks(ctx, dstID)
	moved := false
	for k, v := range src {
		if strings.HasPrefix(k, name+"/") {
			dst[k] = v
			delete(src, k)
			moved = true
		}
	}
	if moved {
		b, _ := json.Marshal(src)
		_ = s.store.SetSetting(ctx, "service_links:"+srcID, string(b))
		b, _ = json.Marshal(dst)
		_ = s.store.SetSetting(ctx, "service_links:"+dstID, string(b))
	}
	if g, ok, _ := s.store.GitStackOf(ctx, srcID, name); ok {
		_ = s.store.DeleteGitStack(ctx, srcID, name)
		g.HostID = dstID
		_ = s.store.SaveGitStack(ctx, g)
	}
	if t, ok, _ := s.store.TrialOf(ctx, srcID, name); ok {
		_ = s.store.DeleteTrial(ctx, srcID, name)
		t.HostID = dstID
		_ = s.store.SaveTrial(ctx, t)
	}
}
