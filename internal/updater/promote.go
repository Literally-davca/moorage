package updater

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/store"
)

// Automatic version tag changes (patch or minor, never major), opt-in per stack.

type promotion struct{ service, oldRef, newRef string }

// skippedTag is the key in SkippedDigests of the version tag a rollback refused.
func skippedTag(service string) string { return "tag:" + service }

// promotions picks the services whose compose tag can be raised.
func promotions(level, compose string, rows []store.ImageCheckRow, skipped map[string]string) []promotion {
	var out []promotion
	for _, r := range rows {
		tag := ""
		switch level {
		case store.TagPatch:
			tag = r.NewerPatch
		case store.TagMinor:
			tag = r.NewerTag
		}
		_, _, cur := engine.ParseImageRef(r.Ref)
		base, ok := strings.CutSuffix(r.Ref, ":"+cur) // a pinned digest has no such suffix
		if tag == "" || !ok || tag == skipped[skippedTag(r.Service)] {
			continue
		}
		p := promotion{service: r.Service, oldRef: r.Ref, newRef: base + ":" + tag}
		// tags built from variables can't be rewritten
		if _, err := engine.RewriteComposeImage(compose, p.service, p.oldRef, p.newRef); err != nil {
			continue
		}
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].service < out[j].service })
	return out
}

// promoteTags raises version tags inside the apply window: snapshot, compose commit, up.
// It reports whether it did anything to the stack.
func (u *Updater) promoteTags(ctx context.Context, h host.Host, he host.Entry, sm engine.StackSummary,
	st store.UpdateSettings, pol store.StackUpdatePolicy, rows []store.ImageCheckRow, now time.Time) bool {
	if pol.TagLevel == "" || sm.Self || he.ReadOnly || !sm.Managed || sm.Busy || sm.Running == 0 {
		return false
	}
	inWin, winStart := InWindow(now, st.WindowStart, st.WindowEnd)
	if !inWin || (!pol.LastAutoAt.IsZero() && !pol.LastAutoAt.Before(winStart)) {
		return false
	}
	// Git would put the old tag back on the next sync
	if _, linked, err := u.st.GitStackOf(ctx, he.ID, sm.Name); linked || err != nil {
		return false
	}
	full, err := h.GetStack(ctx, sm.Name)
	if err != nil || full.Self {
		return false
	}
	todo := promotions(pol.TagLevel, full.Compose, rows, pol.SkippedDigests)
	if len(todo) == 0 {
		return false
	}
	var names []string
	for _, p := range todo {
		names = append(names, p.service+": "+p.oldRef+" → "+p.newRef)
	}
	detail := strings.Join(names, ", ")

	// once per window, whatever happens next
	defer func() {
		cur, err := u.st.StackUpdatePolicy(ctx, he.ID, sm.Name) // a rollback may have changed it
		if err != nil {
			return
		}
		cur.HostID, cur.Stack, cur.LastAutoAt = he.ID, sm.Name, now
		_ = u.st.SaveStackUpdatePolicy(ctx, cur)
	}()
	event := func(text string) {
		if u.events != nil {
			u.events.StackEvent(he.ID, sm.Name, "update", ActorAuto, text)
		}
	}

	if u.TagSnapshot != nil {
		if err := u.TagSnapshot(ctx, he.ID, sm.Name); err != nil {
			event("Version update postponed: the snapshot failed (" + err.Error() + ")")
			return true
		}
	}
	before, err := h.StackImages(ctx, sm.Name)
	if err != nil {
		u.log.Warn("version update: read images", "host", he.ID, "stack", sm.Name, "err", err)
		return true
	}
	var changed []store.ImageUpdateService
	revert := func() {
		if err := u.revertTags(ctx, h, sm.Name, changed, ActorAuto); err != nil {
			u.log.Error("version update: put the old tags back", "host", he.ID, "stack", sm.Name, "err", err)
		}
	}
	for _, p := range todo {
		if _, err := h.ChangeImage(ctx, sm.Name, p.service, p.oldRef, p.newRef, ActorAuto); err != nil {
			event("Version update failed: " + err.Error())
			revert()
			return true
		}
		changed = append(changed, store.ImageUpdateService{Service: p.service, Ref: p.newRef, OldRef: p.oldRef})
	}
	started := u.now()
	// "up" pulls only the new tags, so other services keep the images they run
	op, err := h.RunAction(ctx, sm.Name, "up", ActorAuto)
	if err != nil {
		event("Version update failed: " + err.Error())
		revert()
		return true
	}
	event(detail)
	rec := u.finishUpdate(u.bg(), h, he, sm.Name, ActorAuto, op, before, nil, started)
	u.auditAutoUpdate(ctx, he.ID, sm.Name, rec)
	switch rec.Result {
	case store.UpdateOK:
		if len(st.Channels) > 0 {
			u.sendAutoAppliedNotice(ctx, st.Channels, sm.Name, rec)
		}
		return true
	case store.UpdatePullFailed: // nothing was recreated; the next window tries again
		revert()
	default: // the new version doesn't start: go back and don't try it again
		if _, err := u.Rollback(ctx, he.ID, sm.Name, rec.ID, "auto-rollback"); err != nil {
			u.log.Error("version update: rollback", "host", he.ID, "stack", sm.Name, "err", err)
			event(fmt.Sprintf("Version update failed and the rollback did too: %v", err))
		}
	}
	if len(st.Channels) > 0 {
		u.sendFailureNotice(ctx, st.Channels, sm.Name, rec)
	}
	return true
}

// revertTags writes the previous tags back into the compose file. A service that already
// has its old tag is left alone.
func (u *Updater) revertTags(ctx context.Context, h host.Host, stack string, services []store.ImageUpdateService, author string) error {
	for _, s := range services {
		if s.OldRef == "" {
			continue
		}
		full, err := h.GetStack(ctx, stack)
		if err != nil {
			return err
		}
		// the rewrite from the old tag succeeding means the file already has it
		if _, err := engine.RewriteComposeImage(full.Compose, s.Service, s.OldRef, s.Ref); err == nil {
			continue
		}
		if _, err := h.ChangeImage(ctx, stack, s.Service, s.Ref, s.OldRef, author); err != nil {
			return fmt.Errorf("put %s back to %s: %w", s.Service, s.OldRef, err)
		}
	}
	return nil
}
