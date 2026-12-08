package tui

import (
	"context"
	"fmt"
	"net/url"
	"sync"
	"time"

	"moorage/internal/cli/client"
)

const stackSelectDebounce = 150 * time.Millisecond

type tuiMsg interface {
	isTUIMsg()
}

type msgRefreshDone struct {
	hostID string
	hosts  []client.HostEntry
	stacks []client.StackSummary
	checks []client.Check
	err    error
}

func (msgRefreshDone) isTUIMsg() {}

type msgDetail struct {
	hostID string
	stack  string
	seq    uint64
	detail *client.Stack
	err    error
}

func (msgDetail) isTUIMsg() {}

type msgStats struct {
	hostID string
	stack  string
	seq    uint64
	stats  map[string]client.ContainerStat
}

func (msgStats) isTUIMsg() {}

type msgLogs struct {
	hostID string
	stack  string
	seq    uint64
	logs   []client.LogLine
}

func (msgLogs) isTUIMsg() {}

type msgHistory struct {
	hostID   string
	stack    string
	seq      uint64
	versions []client.Version
}

func (msgHistory) isTUIMsg() {}

type msgChecks struct {
	checks []client.Check
}

func (msgChecks) isTUIMsg() {}

type msgVersion struct {
	hostID string
	stack  string
	seq    uint64
	v      client.Version
	err    error
}

func (msgVersion) isTUIMsg() {}

type msgOpDone struct {
	hostID string
	msg    string
	isErr  bool
}

func (msgOpDone) isTUIMsg() {}

// Run launches the interactive lazydocker-style TUI until the user quits or ctx is cancelled.
func Run(ctx context.Context, c *client.Client, version, initialHost string) error {
	scr, err := EnterScreen()
	if err != nil {
		return err
	}
	defer scr.Close()

	hostID, err := c.ResolveHost(ctx, initialHost)
	if err != nil {
		hostID = "local"
	}

	m := NewModel(c.TransportDescription(), version, hostID)
	m.Busy = true
	m.StatusMsg, m.StatusIsErr = startWarning, startWarning != ""

	keys := make(chan KeyEvent, 32)
	resize := make(chan struct{}, 4)
	resCh := make(chan tuiMsg, 64)
	done := make(chan struct{})
	defer close(done)

	startKeyReader(keys, done)
	stopResize := watchResize(resize)
	defer stopResize()

	draw := func() {
		w, h := scr.Size()
		scr.Draw(Render(m, w, h))
	}
	draw()

	var selSeq uint64
	askStop := make(chan struct{}) // closed to stop the running answer
	cancelAsk := func() {
		select {
		case <-askStop:
		default:
			close(askStop)
		}
	}
	defer cancelAsk()
	var debounceTimer *time.Timer
	var debounceCh <-chan time.Time
	stopDebounce := func() {
		if debounceTimer != nil {
			debounceTimer.Stop()
			debounceTimer = nil
		}
		debounceCh = nil
	}

	startDetailLoad := func(tabOnly bool) {
		sel := m.SelectedStack()
		if sel == nil {
			m.Detail = nil
			m.Stats = map[string]client.ContainerStat{}
			m.Logs = nil
			m.Versions = nil
			return
		}
		selSeq++
		seq := selSeq
		hID := m.HostID
		sName := sel.Name
		tab := m.Tab
		go loadStackDetailAsync(ctx, c, hID, sName, tab, seq, tabOnly, resCh)
	}

	startRefresh := func() {
		hID := m.HostID
		go refreshDataAsync(ctx, c, hID, resCh)
	}

	startRefresh()

	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()

	for {
		select {
		case <-ctx.Done():
			stopDebounce()
			return nil
		case <-resize:
			draw()
		case <-tick.C:
			if !m.Busy && m.Confirm == nil {
				startRefresh()
			}
		case <-debounceCh:
			stopDebounce()
			startDetailLoad(false)
			draw()
		case msg := <-resCh:
			redraw := false
			switch v := msg.(type) {
			case msgRefreshDone:
				if v.hosts != nil {
					m.Hosts = v.hosts
					if m.HostID == "" && len(v.hosts) > 0 {
						m.HostID = v.hosts[0].ID
					}
				}
				if v.checks != nil {
					m.Checks = v.checks
				}
				if v.hostID == m.HostID {
					m.Busy = false
					if v.err != nil {
						m.StatusMsg = v.err.Error()
						m.StatusIsErr = true
					} else {
						m.Stacks = v.stacks
						startDetailLoad(false)
					}
					redraw = true
				}
			case msgDetail:
				sel := m.SelectedStack()
				if v.hostID == m.HostID && sel != nil && sel.Name == v.stack && v.seq == selSeq && v.err == nil && v.detail != nil {
					m.Detail = v.detail
					redraw = true
				}
			case msgStats:
				sel := m.SelectedStack()
				if v.hostID == m.HostID && sel != nil && sel.Name == v.stack && v.seq == selSeq {
					m.Stats = v.stats
					redraw = true
				}
			case msgLogs:
				sel := m.SelectedStack()
				if v.hostID == m.HostID && sel != nil && sel.Name == v.stack && v.seq == selSeq {
					m.Logs = v.logs
					redraw = true
				}
			case msgHistory:
				sel := m.SelectedStack()
				if v.hostID == m.HostID && sel != nil && sel.Name == v.stack && v.seq == selSeq {
					m.Versions = v.versions
					redraw = true
				}
			case msgVersion:
				sel := m.SelectedStack()
				if m.HistDiffOpen && v.hostID == m.HostID && sel != nil && sel.Name == v.stack && v.seq == selSeq {
					if v.err != nil {
						m.HistDiffOpen = false
						m.StatusMsg = v.err.Error()
						m.StatusIsErr = true
					} else {
						m.HistDiff = &v.v
					}
					redraw = true
				}
			case msgChecks:
				m.Checks = v.checks
				redraw = true
			case msgAskEvent:
				m.applyAskEvent(v.ev)
				redraw = m.Ask.Open
			case msgAskDone:
				m.finishAsk(v.err)
				redraw = true
			case msgAskDecided:
				kind := "note"
				if v.isErr {
					kind = "err"
				}
				m.Ask.Lines = append(m.Ask.Lines, AskLine{Kind: kind, Text: v.msg})
				m.nextDraft()
				if !v.isErr {
					startRefresh()
				}
				redraw = true
			case msgOpDone:
				m.Busy = false
				m.StatusMsg = v.msg
				m.StatusIsErr = v.isErr
				startRefresh()
				redraw = true
			}
			if redraw {
				draw()
			}
		case k := <-keys:
			prevStack := ""
			if s := m.SelectedStack(); s != nil {
				prevStack = s.Name
			}
			cmd, dirty := m.HandleKey(k)
			if cmd.Quit {
				stopDebounce()
				return nil
			}
			curStack := ""
			if s := m.SelectedStack(); s != nil {
				curStack = s.Name
			}
			if curStack != prevStack {
				// Clear previous stack's details immediately so stale info is never shown while debouncing.
				m.Detail = nil
				m.Stats = map[string]client.ContainerStat{}
				m.Logs = nil
				m.Versions = nil
				m.HistDiffOpen, m.HistDiff = false, nil
				selSeq++
				dirty = true
			}
			if cmd.Refresh {
				stopDebounce()
				m.Busy = true
				startRefresh()
				dirty = true
			} else if cmd.LoadStack {
				stopDebounce()
				debounceTimer = time.NewTimer(stackSelectDebounce)
				debounceCh = debounceTimer.C
				dirty = true
			} else if cmd.LoadTab {
				stopDebounce()
				startDetailLoad(true)
				dirty = true
			}
			if cmd.RunOp != nil {
				m.Busy = true
				act := cmd.RunOp
				hID := m.HostID
				go execOpAsync(ctx, c, hID, act, resCh)
				dirty = true
			}
			if cmd.LoadVersion != "" {
				if st := m.SelectedStack(); st != nil {
					go loadVersionAsync(ctx, c, m.HostID, st.Name, cmd.LoadVersion, selSeq, resCh)
				}
			}
			if cmd.AskCancel {
				cancelAsk()
			}
			if cmd.Ask {
				cancelAsk()
				askStop = make(chan struct{})
				req := client.AskRequest{Messages: append([]client.AskMessage(nil), m.Ask.History...)}
				req.Context.HostID = m.HostID
				if st := m.SelectedStack(); st != nil {
					req.Context.Stack = st.Name
				}
				go askAsync(ctx, askStop, c, req, resCh)
			}
			if cmd.DecideDraft > 0 {
				go decideDraftAsync(ctx, c, cmd.DecideDraft, cmd.DraftApply, resCh)
			}
			if cmd.ToggleCheckID > 0 {
				id := cmd.ToggleCheckID
				checksSnap := append([]client.Check(nil), m.Checks...)
				go toggleCheckAsync(ctx, c, checksSnap, id, resCh)
				dirty = true
			}
			if dirty {
				draw()
			}
		}
	}
}

func refreshDataAsync(ctx context.Context, c *client.Client, hostID string, resCh chan<- tuiMsg) {
	var wg sync.WaitGroup
	var hosts []client.HostEntry
	var stacks []client.StackSummary
	var checks []client.Check
	var stackErr error

	wg.Add(3)
	go func() {
		defer wg.Done()
		if h, err := c.Hosts(ctx); err == nil {
			hosts = h
		}
		c.LoadCoolifyNames(ctx)
	}()
	go func() {
		defer wg.Done()
		var stResp struct {
			Stacks []client.StackSummary `json:"stacks"`
		}
		if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks", &stResp); err != nil {
			stackErr = err
		} else {
			stacks = stResp.Stacks
		}
	}()
	go func() {
		defer wg.Done()
		var ch []client.Check
		if err := c.Get(ctx, "/api/checks", &ch); err == nil {
			checks = ch
		}
	}()
	wg.Wait()

	for i := range stacks {
		stacks[i].DisplayName = c.StackDisplayName(hostID, stacks[i].Name, stacks[i].DisplayName)
	}
	select {
	case resCh <- msgRefreshDone{hostID: hostID, hosts: hosts, stacks: stacks, checks: checks, err: stackErr}:
	case <-ctx.Done():
	}
}

func loadStackDetailAsync(ctx context.Context, c *client.Client, hostID, stackName string, tab Tab, seq uint64, tabOnly bool, resCh chan<- tuiMsg) {
	base := "/api/hosts/" + url.PathEscape(hostID) + "/stacks/" + url.PathEscape(stackName)
	var wg sync.WaitGroup

	if !tabOnly {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var det client.Stack
			err := c.Get(ctx, base, &det)
			if err == nil {
				det.DisplayName = c.StackDisplayName(hostID, det.Name, det.DisplayName)
			}
			select {
			case resCh <- msgDetail{hostID: hostID, stack: stackName, seq: seq, detail: &det, err: err}:
			case <-ctx.Done():
			}
		}()
	}

	switch tab {
	case TabContainers:
		wg.Add(1)
		go func() {
			defer wg.Done()
			var stats []client.ContainerStat
			if err := c.Get(ctx, base+"/stats", &stats); err == nil {
				mp := make(map[string]client.ContainerStat, len(stats))
				for _, s := range stats {
					mp[s.ID] = s
				}
				select {
				case resCh <- msgStats{hostID: hostID, stack: stackName, seq: seq, stats: mp}:
				case <-ctx.Done():
				}
			}
		}()
	case TabLogs:
		wg.Add(1)
		go func() {
			defer wg.Done()
			var logsResp struct {
				Lines []client.LogLine `json:"lines"`
			}
			if err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/logs/history?stack="+url.QueryEscape(stackName)+"&tail=100", &logsResp); err == nil {
				select {
				case resCh <- msgLogs{hostID: hostID, stack: stackName, seq: seq, logs: logsResp.Lines}:
				case <-ctx.Done():
				}
			}
		}()
	case TabHistory:
		wg.Add(1)
		go func() {
			defer wg.Done()
			var vers []client.Version
			if err := c.Get(ctx, base+"/history", &vers); err == nil {
				select {
				case resCh <- msgHistory{hostID: hostID, stack: stackName, seq: seq, versions: vers}:
				case <-ctx.Done():
				}
			}
		}()
	case TabChecks:
		wg.Add(1)
		go func() {
			defer wg.Done()
			var checks []client.Check
			if err := c.Get(ctx, "/api/checks", &checks); err == nil {
				select {
				case resCh <- msgChecks{checks: checks}:
				case <-ctx.Done():
				}
			}
		}()
	}

	wg.Wait()
}

func loadVersionAsync(ctx context.Context, c *client.Client, hostID, stack, hash string, seq uint64, resCh chan<- tuiMsg) {
	var v client.Version
	err := c.Get(ctx, "/api/hosts/"+url.PathEscape(hostID)+"/stacks/"+url.PathEscape(stack)+"/history/"+url.PathEscape(hash), &v)
	select {
	case resCh <- msgVersion{hostID: hostID, stack: stack, seq: seq, v: v, err: err}:
	case <-ctx.Done():
	}
}

func execOpAsync(ctx context.Context, c *client.Client, hostID string, act *ConfirmAction, resCh chan<- tuiMsg) {
	hEsc := url.PathEscape(hostID)
	sEsc := url.PathEscape(act.Stack)
	var done msgOpDone
	done.hostID = hostID
	if act.Action == "rollback" {
		var resp map[string]any
		if err := c.Post(ctx, fmt.Sprintf("/api/hosts/%s/stacks/%s/restore", hEsc, sEsc), map[string]any{
			"hash":   act.Hash,
			"deploy": true,
		}, &resp); err != nil {
			done.msg = err.Error()
			done.isErr = true
		} else {
			done.msg = fmt.Sprintf("Rolled back & deployed %s.", act.Stack)
		}
	} else {
		var op client.Op
		if err := c.Post(ctx, fmt.Sprintf("/api/hosts/%s/stacks/%s/actions/%s", hEsc, sEsc, url.PathEscape(act.Action)), nil, &op); err != nil {
			done.msg = err.Error()
			done.isErr = true
		} else {
			done.msg = fmt.Sprintf("Started %s on %s.", act.Action, act.Stack)
		}
	}
	select {
	case resCh <- done:
	case <-ctx.Done():
	}
}

func toggleCheckAsync(ctx context.Context, c *client.Client, checks []client.Check, id int64, resCh chan<- tuiMsg) {
	for _, ch := range checks {
		if ch.ID != id {
			continue
		}
		next := !ch.Enabled
		payload := map[string]any{
			"name":     ch.Name,
			"kind":     ch.Kind,
			"target":   ch.Target,
			"hostId":   ch.HostID,
			"stack":    ch.Stack,
			"interval": ch.Interval,
			"enabled":  next,
		}
		var done msgOpDone
		if err := c.Put(ctx, fmt.Sprintf("/api/checks/%d", id), payload, nil); err != nil {
			done.msg = err.Error()
			done.isErr = true
		} else {
			done.msg = fmt.Sprintf("Check %q enabled=%v.", ch.Name, next)
		}
		select {
		case resCh <- done:
		case <-ctx.Done():
		}
		return
	}
}
