package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/spf13/cobra"

	"moorage/internal/assistant"
	"moorage/internal/cli/client"
)

// maxPiped caps text piped into `moorage ask` (the hub allows 32 KiB per message).
const maxPiped = 24 << 10

type askOpts struct {
	json, thinking bool
	provider       string
	model          string
	stack          string
	allow          []string
}

func newAskCmd(o *rootOpts) *cobra.Command {
	a := &askOpts{}
	cmd := &cobra.Command{
		Use:   "ask [question]",
		Short: "Ask the Moorage assistant (no question: interactive chat)",
		Long: `Ask the Moorage assistant from the terminal: same tools, limits and approval rules
as the web panel. Without a question it opens an interactive chat (Ctrl+C stops an
answer, Ctrl+D or "exit" leaves). Text piped in is attached to the question with
passwords and tokens masked:

  docker logs app 2>&1 | tail -100 | moorage ask "why does it crash?"

Proposed changes are shown as a diff and need an explicit y; there is no --yes for them.
Exit codes: 0 answer, 2 assistant off or monthly limit reached, 1 other errors.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAsk(cmd, o, a, strings.TrimSpace(strings.Join(args, " ")))
		},
	}
	f := cmd.Flags()
	f.BoolVar(&a.json, "json", false, "print the final answer and proposals as JSON")
	f.BoolVar(&a.thinking, "thinking", false, "show the model's thinking where it returns it")
	f.StringVar(&a.provider, "provider", "", "provider id (admin; default from the hub settings)")
	f.StringVar(&a.model, "model", "", "model (admin; default from the hub settings)")
	f.StringVar(&a.stack, "stack", "", "stack the question is about")
	f.StringSliceVar(&a.allow, "allow", nil, "data the assistant may read without asking: logs, audit")
	return cmd
}

// isTTY: r is a terminal (a test's reader or a pipe is not).
func isTTY(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

func runAsk(cmd *cobra.Command, o *rootOpts, a *askOpts, question string) error {
	ctx := cmd.Context()
	if ctx == nil {
		ctx = context.Background()
	}
	c, hostID, err := o.connect(ctx)
	if err != nil {
		return err
	}
	stdinTTY := isTTY(cmd.InOrStdin())
	if !stdinTTY {
		piped, _ := io.ReadAll(io.LimitReader(cmd.InOrStdin(), maxPiped+1))
		text := strings.TrimSpace(assistant.MaskSecretPatterns(string(piped)))
		if len(text) > maxPiped {
			text = text[len(text)-maxPiped:] // keep the end: logs end with the failure
		}
		switch {
		case question == "" && text == "":
			return errors.New("ask a question: moorage ask \"…\"")
		case question == "":
			question = text
		case text != "":
			question += "\n\nInput:\n```\n" + text + "\n```"
		}
	}
	s := &askSession{c: c, out: cmd.OutOrStdout(), errOut: cmd.ErrOrStderr(), opts: a, hostID: hostID, interactive: stdinTTY && !a.json, in: bufio.NewReader(cmd.InOrStdin())}
	if question != "" {
		return s.turn(ctx, question)
	}
	if !stdinTTY {
		return errors.New("ask a question: moorage ask \"…\"")
	}
	return s.repl(ctx)
}

// askSession is one conversation; the hub keeps no history, so it is sent every turn.
type askSession struct {
	c           *client.Client
	out, errOut io.Writer
	opts        *askOpts
	hostID      string
	interactive bool
	history     []client.AskMessage
	allow       []string
	in          *bufio.Reader
}

func (s *askSession) repl(ctx context.Context) error {
	fmt.Fprintln(s.errOut, "Moorage assistant – ask anything; Ctrl+C stops an answer, Ctrl+D leaves.")
	for {
		fmt.Fprint(s.errOut, "\n› ")
		line, err := s.in.ReadString('\n')
		q := strings.TrimSpace(line)
		if q == "exit" || q == "quit" || (err != nil && q == "") {
			fmt.Fprintln(s.errOut)
			return nil
		}
		if q == "" {
			continue
		}
		if err := s.turn(ctx, q); err != nil {
			var ex *exitError
			if errors.As(err, &ex) {
				return err // assistant off / limit: no point in asking again
			}
			fmt.Fprintln(s.errOut, "Error:", err)
		}
	}
}

// turn sends one question and prints the answer; Ctrl+C stops only this answer.
func (s *askSession) turn(ctx context.Context, q string) error {
	s.history = append(s.history, client.AskMessage{Role: "user", Text: q})
	tctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	res, err := s.send(tctx)
	if tctx.Err() != nil && ctx.Err() == nil {
		fmt.Fprintln(s.errOut, "\n(stopped)")
		s.history = s.history[:len(s.history)-1]
		return nil
	}
	if err != nil {
		s.history = s.history[:len(s.history)-1]
		return askErr(err)
	}
	if res.permission != "" && s.interactive && s.yesNo(fmt.Sprintf("The assistant asks to read %s. Allow for this chat?", res.permission)) {
		s.allow = append(s.allow, res.permission)
		res, err = s.send(tctx)
		if err != nil {
			s.history = s.history[:len(s.history)-1]
			return askErr(err)
		}
	}
	s.history = append(s.history, client.AskMessage{Role: "assistant", Text: res.text})
	if s.opts.json {
		return printJSON(s.out, map[string]any{"answer": res.text, "model": res.model, "proposals": res.drafts, "error": res.errText})
	}
	s.decide(ctx, res.drafts)
	if res.errText != "" {
		return &exitError{code: 1, err: errors.New(res.errText)}
	}
	return nil
}

type askResult struct {
	text, model, permission, errText string
	drafts                           []*client.AskAction
}

func (s *askSession) send(ctx context.Context) (askResult, error) {
	var res askResult
	req := client.AskRequest{Messages: s.history, Allow: append(append([]string{}, s.opts.allow...), s.allow...), Provider: s.opts.provider, Model: s.opts.model}
	req.Context.HostID, req.Context.Stack = s.hostID, s.opts.stack
	var b strings.Builder // the answer as it streams
	err := s.c.AssistantChat(ctx, req, func(ev client.AskEvent) {
		switch ev.Type {
		case "model":
			res.model = ev.Model
			if !s.opts.json && s.interactive {
				fmt.Fprintf(s.errOut, "[%s]\n", ev.Model)
			}
		case "delta":
			b.WriteString(ev.Text)
			if !s.opts.json {
				fmt.Fprint(s.out, ev.Text)
			}
		case "text":
			if !ev.Streamed {
				b.WriteString(ev.Text)
				if !s.opts.json {
					fmt.Fprint(s.out, ev.Text)
				}
			} else if b.Len() == 0 {
				b.WriteString(ev.Text)
			}
			if !s.opts.json {
				fmt.Fprintln(s.out)
			}
		case "thinking":
			if s.opts.thinking && !s.opts.json {
				fmt.Fprint(s.errOut, ev.Text)
			}
		case "tool":
			if !s.opts.json {
				fmt.Fprintf(s.errOut, "· %s %s\n", firstNonEmptyStr(ev.Label, ev.Tool), ev.Target)
			}
		case "action":
			if ev.Action != nil && ev.Action.Done {
				if !s.opts.json {
					fmt.Fprintf(s.out, "✓ %s: %s\n", ev.Action.Title, ev.Action.Result)
				}
			} else if ev.Action != nil && ev.Action.DraftID > 0 {
				res.drafts = append(res.drafts, ev.Action)
			}
		case "permission":
			res.permission = ev.Permission
			if !s.opts.json && !s.interactive {
				fmt.Fprintf(s.errOut, "The assistant wants to read %s; run again with --allow %s.\n", ev.Permission, ev.Permission)
			}
		case "choice":
			if ev.Choice != nil && !s.opts.json {
				fmt.Fprintln(s.out, ev.Choice.Question)
				for i, opt := range ev.Choice.Options {
					fmt.Fprintf(s.out, "  %d. %s\n", i+1, opt)
				}
				fmt.Fprintln(s.errOut, "(answer with the option text)")
			}
		case "note": // a tolerated fallback, e.g. the thinking setting was refused
			if !s.opts.json {
				fmt.Fprintln(s.errOut, ev.Text)
			}
		case "error":
			res.errText = ev.Text
			if !s.opts.json {
				fmt.Fprintln(s.errOut, "Error:", ev.Text)
			}
		}
		for _, l := range ev.Links {
			if !s.opts.json {
				fmt.Fprintf(s.out, "→ %s: %s\n", l.Service, l.URL)
			}
		}
	})
	res.text = b.String()
	return res, err
}

// decide shows each proposal and asks for an explicit answer (never --yes).
func (s *askSession) decide(ctx context.Context, drafts []*client.AskAction) {
	for _, d := range drafts {
		fmt.Fprintf(s.out, "\nProposed: %s", d.Title)
		if d.Stack != "" {
			fmt.Fprintf(s.out, " (%s)", d.Stack)
		}
		fmt.Fprintln(s.out)
		if d.Impact != "" {
			fmt.Fprintln(s.out, "Impact:", d.Impact)
		}
		for _, w := range d.Widens {
			fmt.Fprintln(s.out, "Gives Moorage access to:", w)
		}
		for _, r := range d.Removes {
			fmt.Fprintln(s.out, "Removes:", r)
		}
		if d.Diff != "" {
			fmt.Fprintln(s.out, d.Diff)
		}
		if !s.interactive {
			fmt.Fprintln(s.errOut, "Not applied: run moorage ask in a terminal or use the web assistant panel to apply it.")
			continue
		}
		apply := s.yesNo("Apply?")
		if err := s.c.DecideDraft(ctx, d.DraftID, apply); err != nil {
			var api *client.APIError
			if errors.As(err, &api) && api.Status == 403 {
				fmt.Fprintln(s.errOut, "Only an admin can apply proposals; this token can't.")
				continue
			}
			fmt.Fprintln(s.errOut, "Error:", err)
			continue
		}
		if apply {
			fmt.Fprintln(s.out, "Applied.")
		} else {
			fmt.Fprintln(s.out, "Rejected.")
		}
	}
}

func (s *askSession) yesNo(prompt string) bool {
	fmt.Fprintf(s.errOut, "%s [y/N]: ", prompt)
	line, _ := s.in.ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes"
}

// askErr maps "assistant off" and "limit reached" to exit code 2.
func askErr(err error) error {
	var api *client.APIError
	if errors.As(err, &api) && (api.Status == 429 || (api.Status == 403 && strings.Contains(api.Message, "add-on is off"))) {
		return &exitError{code: 2, err: errors.New(api.Message)}
	}
	return err
}

func firstNonEmptyStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// exitError carries an exit code other than 1 to main.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

// ExitCode is the process exit code for an error returned by Execute.
func ExitCode(err error) int {
	var ex *exitError
	if errors.As(err, &ex) {
		return ex.code
	}
	return 1
}
