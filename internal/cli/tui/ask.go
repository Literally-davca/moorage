package tui

import (
	"context"
	"fmt"
	"strings"

	"moorage/internal/cli/client"
)

// Assistant panel (key a): the same chat as `moorage ask`, with the selected stack as
// context. Proposals are decided with y / n, one at a time; nothing is applied silently.

// AskLine is one line group of the conversation as shown.
type AskLine struct {
	Kind string // you | ai | tool | note | err
	Text string
}

type askState struct {
	Open    bool
	Input   string
	Lines   []AskLine
	History []client.AskMessage
	Busy    bool
	Scroll  int // lines scrolled up from the bottom
	Drafts  []*client.AskAction
	Draft   *client.AskAction // waiting for y / n
	answer  strings.Builder
	inAI    bool // the last line is the answer being streamed
}

type msgAskEvent struct{ ev client.AskEvent }
type msgAskDone struct{ err error }
type msgAskDecided struct {
	msg   string
	isErr bool
}

func (msgAskEvent) isTUIMsg()   {}
func (msgAskDone) isTUIMsg()    {}
func (msgAskDecided) isTUIMsg() {}

// handleAskKey handles keys while the panel is open; ok=false lets the key fall through.
func (m *Model) handleAskKey(k KeyEvent) (ActionCmd, bool, bool) {
	a := &m.Ask
	if a.Draft != nil {
		switch {
		case k.Kind == KeyRune && (k.Rune == 'y' || k.Rune == 'Y'):
			id := a.Draft.DraftID
			a.Draft = nil
			return ActionCmd{DecideDraft: id, DraftApply: true}, true, true
		case k.Kind == KeyEsc || (k.Kind == KeyRune && (k.Rune == 'n' || k.Rune == 'N')):
			id := a.Draft.DraftID
			a.Draft = nil
			return ActionCmd{DecideDraft: id}, true, true
		}
		return ActionCmd{}, false, true
	}
	switch k.Kind {
	case KeyEsc:
		a.Open = false
		return ActionCmd{AskCancel: a.Busy}, true, true
	case KeyEnter:
		q := strings.TrimSpace(a.Input)
		if q == "" || a.Busy {
			return ActionCmd{}, false, true
		}
		a.Input, a.Scroll, a.Busy = "", 0, true
		a.Lines = append(a.Lines, AskLine{Kind: "you", Text: q})
		a.History = append(a.History, client.AskMessage{Role: "user", Text: q})
		a.answer.Reset()
		a.inAI = false
		return ActionCmd{Ask: true}, true, true
	case KeyBackspace:
		if r := []rune(a.Input); len(r) > 0 {
			a.Input = string(r[:len(r)-1])
		}
		return ActionCmd{}, true, true
	case KeyPageUp, KeyUp:
		a.Scroll += scrollStep(k)
		return ActionCmd{}, true, true
	case KeyPageDown, KeyDown:
		a.Scroll = max(0, a.Scroll-scrollStep(k))
		return ActionCmd{}, true, true
	case KeyRune:
		if k.Rune >= ' ' {
			a.Input += string(k.Rune)
			return ActionCmd{}, true, true
		}
	}
	return ActionCmd{}, false, false
}

// applyAskEvent folds one streamed event into the panel.
func (m *Model) applyAskEvent(ev client.AskEvent) {
	a := &m.Ask
	appendAI := func(t string) {
		a.answer.WriteString(t)
		if a.inAI {
			a.Lines[len(a.Lines)-1].Text += t
			return
		}
		a.Lines = append(a.Lines, AskLine{Kind: "ai", Text: t})
		a.inAI = true
	}
	switch ev.Type {
	case "delta":
		appendAI(ev.Text)
	case "text":
		if !ev.Streamed {
			appendAI(ev.Text)
		}
		a.inAI = false
	case "tool":
		a.Lines = append(a.Lines, AskLine{Kind: "tool", Text: strings.TrimSpace(firstNonEmpty(ev.Label, ev.Tool) + " " + ev.Target)})
		a.inAI = false
	case "action":
		if ev.Action == nil {
			break
		}
		if ev.Action.Done {
			a.Lines = append(a.Lines, AskLine{Kind: "note", Text: "Done: " + ev.Action.Title + " " + ev.Action.Result})
		} else if ev.Action.DraftID > 0 {
			a.Drafts = append(a.Drafts, ev.Action)
		}
	case "permission":
		a.Lines = append(a.Lines, AskLine{Kind: "note", Text: "The assistant wants to read " + ev.Permission + "; allow it in the web panel or with moorage ask --allow " + ev.Permission + "."})
	case "choice":
		if ev.Choice != nil {
			t := ev.Choice.Question
			for i, o := range ev.Choice.Options {
				t += fmt.Sprintf("\n  %d. %s", i+1, o)
			}
			a.Lines = append(a.Lines, AskLine{Kind: "ai", Text: t + "\n(type your answer)"})
			a.inAI = false
		}
	case "error":
		a.Lines = append(a.Lines, AskLine{Kind: "err", Text: ev.Text})
		a.inAI = false
	}
	for _, l := range ev.Links {
		a.Lines = append(a.Lines, AskLine{Kind: "note", Text: l.Service + ": " + l.URL})
		a.inAI = false
	}
}

// finishAsk closes an answer and offers the first proposal.
func (m *Model) finishAsk(err error) {
	a := &m.Ask
	a.Busy, a.inAI = false, false
	if err != nil {
		a.Lines = append(a.Lines, AskLine{Kind: "err", Text: err.Error()})
		a.History = a.History[:max(0, len(a.History)-1)] // the question can be asked again
		return
	}
	a.History = append(a.History, client.AskMessage{Role: "assistant", Text: a.answer.String()})
	m.nextDraft()
}

func (m *Model) nextDraft() {
	a := &m.Ask
	if a.Draft == nil && len(a.Drafts) > 0 {
		a.Draft, a.Drafts = a.Drafts[0], a.Drafts[1:]
	}
}

func scrollStep(k KeyEvent) int {
	if k.Kind == KeyPageUp || k.Kind == KeyPageDown {
		return 10
	}
	return 1
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// askAsync streams one answer; closing stop ends it (Esc), runCtx ends with the TUI.
func askAsync(runCtx context.Context, stop <-chan struct{}, c *client.Client, req client.AskRequest, resCh chan<- tuiMsg) {
	askCtx, cancel := context.WithCancel(runCtx)
	defer cancel()
	go func() {
		select {
		case <-stop:
			cancel()
		case <-askCtx.Done():
		}
	}()
	err := c.AssistantChat(askCtx, req, func(ev client.AskEvent) {
		select {
		case resCh <- msgAskEvent{ev}:
		case <-askCtx.Done():
		}
	})
	if askCtx.Err() != nil && runCtx.Err() == nil {
		err = fmt.Errorf("stopped")
	}
	select {
	case resCh <- msgAskDone{err}:
	case <-runCtx.Done():
	}
}

func decideDraftAsync(ctx context.Context, c *client.Client, id int64, apply bool, resCh chan<- tuiMsg) {
	var d msgAskDecided
	if err := c.DecideDraft(ctx, id, apply); err != nil {
		d.msg, d.isErr = err.Error(), true
	} else if apply {
		d.msg = "Applied."
	} else {
		d.msg = "Rejected."
	}
	select {
	case resCh <- d:
	case <-ctx.Done():
	}
}

// renderAskBox draws the panel: conversation, then the input line or the proposal.
func renderAskBox(m *Model, width, height int) []string {
	a := &m.Ask
	innerW := max(10, width-2)
	var rows []string
	for _, l := range a.Lines {
		prefix, color := "", ""
		switch l.Kind {
		case "you":
			prefix, color = "› ", fgBuoy
		case "tool":
			prefix, color = "· ", fgMist
		case "note":
			prefix, color = "", fgGreen
		case "err":
			prefix, color = "! ", fgRed
		}
		for _, w := range wrapText(prefix+l.Text, innerW) {
			rows = append(rows, color+w+ansiReset)
		}
		rows = append(rows, "")
	}
	var foot []string
	if d := a.Draft; d != nil {
		foot = append(foot, fgFoam+ansiBold+"Proposed: "+d.Title+ansiReset)
		if d.Impact != "" {
			foot = append(foot, wrapText("Impact: "+d.Impact, innerW)...)
		}
		for _, w := range append(append([]string{}, d.Widens...), d.Removes...) {
			foot = append(foot, wrapText("! "+w, innerW)...)
		}
		for _, l := range strings.Split(d.Diff, "\n") {
			color := ""
			if strings.HasPrefix(l, "+") {
				color = fgGreen
			} else if strings.HasPrefix(l, "-") {
				color = fgRed
			}
			foot = append(foot, color+truncRunes(l, innerW)+ansiReset)
		}
		foot = append(foot, fgBuoy+"Apply? [y] apply · [n / Esc] reject"+ansiReset)
	} else if a.Busy {
		foot = append(foot, fgMist+"Thinking… (Esc closes and stops)"+ansiReset)
	} else {
		foot = append(foot, fgBuoy+"› "+ansiReset+truncRunes(lastRunes(a.Input, innerW-4), innerW-3)+"_")
	}
	contentH := height - 2
	if len(foot) > contentH/2 {
		foot = append(foot[:contentH/2-1], foot[len(foot)-1]) // keep the question visible
	}
	room := max(0, contentH-len(foot))
	end := len(rows) - a.Scroll
	if end < room {
		end = min(len(rows), room)
		a.Scroll = len(rows) - end
	}
	start := max(0, end-room)
	inner := append(append([]string{}, rows[start:end]...), make([]string, room-(end-start))...)
	title := "Assistant"
	if st := m.SelectedStack(); st != nil {
		title += " · " + m.StackLabel(*st)
	}
	return boxFrame(title, true, append(inner, foot...), width, height)
}

// wrapText breaks plain text into lines of at most w runes, at spaces where it can.
func wrapText(s string, w int) []string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		r := []rune(para)
		for len(r) > w {
			cut := w
			for i := w; i > w/2; i-- {
				if r[i] == ' ' {
					cut = i
					break
				}
			}
			out = append(out, string(r[:cut]))
			r = []rune(strings.TrimLeft(string(r[cut:]), " "))
		}
		out = append(out, string(r))
	}
	return out
}

func truncRunes(s string, w int) string {
	if r := []rune(s); len(r) > w {
		return string(r[:max(0, w-1)]) + "…"
	}
	return s
}

func lastRunes(s string, w int) string {
	if r := []rune(s); len(r) > w {
		return string(r[len(r)-w:])
	}
	return s
}
