package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/lint"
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
	Problems []string `json:"problems"` // the move can't start
	Warnings []string `json:"warnings"`
	Outside  []string `json:"outside"` // bind mounts that stay behind
	Bytes    int64    `json:"bytes"`   // data to move (estimate, uncompressed)
}

type moveStatus struct {
	Target string    `json:"target"`
	Step   string    `json:"step"`
	Done   bool      `json:"done"`
	Error  string    `json:"error,omitempty"`
	At     time.Time `json:"at"`
}

var moves sync.Map // source host/stack → *moveStatus

type moveReq struct {
	Target        string `json:"target"`
	Confirm       bool   `json:"confirm"`
	AcceptOutside bool   `json:"acceptOutside"`
}

func (s *Server) checkMove(ctx context.Context, src host.Host, srcID, name, targetID string) (moveCheck, host.Host, engine.Stack) {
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
	if _, err := th.GetStack(ctx, name); err == nil {
		c.Problems = append(c.Problems, te.Name+" already has a stack called "+name+".")
	}
	if _, ok := src.(host.Snapshotter); !ok {
		c.Problems = append(c.Problems, "This host can't take snapshots (update its agent).")
	}
	if _, ok := th.(host.Snapshotter); !ok {
		c.Problems = append(c.Problems, te.Name+" can't take snapshots (update its agent).")
	}
	for _, is := range lint.Lint(ctx, st.Compose, st.Env, lint.Options{Name: name, Running: s.runningPorts(ctx, targetID, th, "")}) {
		if is.Code == "port-taken" {
			c.Problems = append(c.Problems, "On "+te.Name+": "+is.Message)
		}
	}
	if sn, ok := src.(host.Snapshotter); ok {
		if plan, err := sn.SnapshotPlan(ctx, name, ""); err == nil {
			c.Bytes = plan.Estimate
			for _, p := range plan.Sources {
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
	if len(st.Containers) > 0 {
		c.Warnings = append(c.Warnings, "The stack stops for the move and stays stopped on this host.")
	}
	c.Warnings = append(c.Warnings, "Images are pulled on "+te.Name+": an image without a build for its CPU (arm64 vs amd64) fails at the start, and the old stack can be started again.")
	return c, th, st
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
	check, th, st := s.checkMove(ctx, src, srcID, name, req.Target)
	if !req.Confirm || len(check.Problems) > 0 {
		writeJSON(w, http.StatusOK, check)
		return
	}
	if len(check.Outside) > 0 && !req.AcceptOutside {
		writeErr(w, http.StatusPreconditionRequired, "Some bind mounts stay on this host: confirm to move without them.")
		return
	}
	key := srcID + "/" + name
	status := &moveStatus{Target: req.Target, Step: "Stopping the stack", At: time.Now()}
	if _, busy := moves.LoadOrStore(key, status); busy {
		if cur, _ := moves.Load(key); cur != nil && !cur.(*moveStatus).Done {
			writeErr(w, http.StatusConflict, "This stack is already moving.")
			return
		}
		moves.Store(key, status)
	}
	user := currentUser(r).Username
	setAuditStack(r, name)
	s.stackEvent(r, name, "edit", "Moving to host "+req.Target)
	go s.runMove(src, th, srcID, req.Target, name, st, user, status)
	writeJSON(w, http.StatusAccepted, status)
}

// moveState: GET /api/hosts/{host}/stacks/{name}/move – the running or last move.
func (s *Server) moveState(w http.ResponseWriter, r *http.Request) {
	if v, ok := moves.Load(r.PathValue("host") + "/" + r.PathValue("name")); ok {
		writeJSON(w, http.StatusOK, v)
		return
	}
	writeJSON(w, http.StatusOK, nil)
}

func (s *Server) runMove(src, dst host.Host, srcID, dstID, name string, st engine.Stack, user string, status *moveStatus) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Hour)
	defer cancel()
	step := func(msg string) { status.Step, status.At = msg, time.Now() }
	fail := func(err error) {
		status.Error, status.Done = err.Error(), true
		s.log.Warn("stack move failed", "stack", name, "from", srcID, "to", dstID, "step", status.Step, "err", err)
	}
	srcSn, dstSn := src.(host.Snapshotter), dst.(host.Snapshotter)

	if len(st.Containers) > 0 {
		if err := runAndWait(ctx, src, name, "stop", user); err != nil {
			fail(err)
			return
		}
	}
	step("Taking a snapshot")
	op, err := srcSn.CreateSnapshot(ctx, name, engine.SnapshotRequest{Mode: "stop", Kind: "manual", Note: "Move to " + dstID, Author: user})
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
	snap := list[0]

	step("Saving the files on the target")
	if err := dst.Save(ctx, name, st.Compose, st.Env, user, true); err != nil {
		fail(err)
		return
	}
	step("Copying the data")
	pr, pw := io.Pipe()
	go func() {
		_, err := srcSn.DownloadSnapshot(ctx, name, snap.ID, pw)
		pw.CloseWithError(err)
	}()
	m, err := dstSn.ImportSnapshot(ctx, name, pr)
	pr.Close()
	if err != nil {
		fail(fmt.Errorf("copy: %w", err))
		return
	}
	step("Restoring the data")
	op, err = dstSn.RestoreSnapshot(ctx, name, m.ID, engine.RestoreRequest{Scope: "data", Author: user})
	if err == nil {
		err = waitOp(ctx, dst, op.ID)
	}
	if err != nil {
		fail(fmt.Errorf("restore: %w", err))
		return
	}
	step("Starting on the target")
	if err := runAndWait(ctx, dst, name, "up", user); err != nil {
		fail(err)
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
