// Package standby runs the two hubs that don't act: the passive standby, which only
// fetches copies and waits to be promoted, and a fenced hub that a newer one replaced.
package standby

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"moorage/internal/api"
	"moorage/internal/store"
	"moorage/internal/tunnel"
)

// interval between copies; a variable for tests.
var interval = time.Minute

// Options of a passive standby.
type Options struct {
	Primary   string // MOORAGE_STANDBY_OF
	Code      string // MOORAGE_JOIN_TOKEN, first start only
	DataDir   string
	StacksDir string // "" in hub mode
	Listen    string
	Version   string
}

// status is what the screen shows; it survives restarts in state.json.
type status struct {
	LastCopy time.Time `json:"lastCopy"`
	Version  string    `json:"version"` // of the primary
	Solo     []string  `json:"solo"`
	Error    string    `json:"-"`
}

// Promoted says where a promoted standby came from.
type Promoted struct {
	Primary string    `json:"primary"`
	At      time.Time `json:"at"`
	Epoch   int       `json:"epoch"`
}

func dir(dataDir string) string { return filepath.Join(dataDir, "standby") }

// Reset forgets the standby pairing, copies and promotion of this data folder. A replaced
// hub does that, so that it can pair as the new standby.
func Reset(dataDir string) { _ = os.RemoveAll(dir(dataDir)) }

// FenceOld keeps telling the hub this one was copied from to stop, until it heard.
func FenceOld(ctx context.Context, ca *tunnel.CA, primary string, epoch int, log *slog.Logger) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := tunnel.SendFence(ctx, ca, primary, epoch); err == nil {
			log.Warn("the old hub was told to stop", "primary", primary)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// WasPromoted reports whether this data folder already took over: MOORAGE_STANDBY_OF is
// ignored from then on.
func WasPromoted(dataDir string) (Promoted, bool) {
	var p Promoted
	b, err := os.ReadFile(filepath.Join(dir(dataDir), "promoted.json"))
	return p, err == nil && json.Unmarshal(b, &p) == nil
}

type node struct {
	opt    Options
	client *tunnel.Standby
	log    *slog.Logger

	mu       sync.Mutex
	st       status
	code     string // unlocks Promote
	attempts int
	promoted chan struct{}
}

func (n *node) path(name string) string { return filepath.Join(dir(n.opt.DataDir), name) }

func newNode(opt Options, log *slog.Logger) (*node, error) {
	n := &node{opt: opt, log: log, promoted: make(chan struct{}),
		client: &tunnel.Standby{Primary: tunnel.CleanHubAddr(opt.Primary), Dir: dir(opt.DataDir)}}
	if err := os.MkdirAll(dir(opt.DataDir), 0o700); err != nil {
		return nil, err
	}
	if b, err := os.ReadFile(n.path("state.json")); err == nil {
		_ = json.Unmarshal(b, &n.st)
	}
	// like the setup code: whoever can read this machine's log or data may promote
	if b, err := os.ReadFile(n.path("promote-code")); err == nil {
		n.code = strings.TrimSpace(string(b))
	}
	if len(n.code) < 16 {
		b := make([]byte, 15)
		rand.Read(b) //nolint:errcheck // never fails
		n.code = base64.RawURLEncoding.EncodeToString(b)
		if err := os.WriteFile(n.path("promote-code"), []byte(n.code), 0o600); err != nil {
			return nil, err
		}
	}
	return n, nil
}

// pull fetches one copy. The last good one is replaced only by a complete, readable one.
func (n *node) pull(ctx context.Context) error {
	if !n.client.Paired() {
		if n.opt.Code == "" {
			return errors.New("not paired yet: set MOORAGE_JOIN_TOKEN to a standby code from the hub (Settings → Backups → Standby hub)")
		}
		if err := n.client.Pair(ctx, n.opt.Code); err != nil {
			return fmt.Errorf("pairing failed: %w", err)
		}
		n.log.Info("paired with the hub", "primary", n.client.Primary)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	res, err := n.client.Fetch(ctx, n.opt.Version)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if schema, _ := strconv.Atoi(res.Header.Get(tunnel.HeaderSchema)); schema > store.SchemaVersion() {
		return fmt.Errorf("the hub runs a newer Moorage (%s) than this standby (%s): update the standby", res.Header.Get(tunnel.HeaderVer), n.opt.Version)
	}
	tmp := n.path("copy.tmp")
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, res.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		var pw string
		if pw, err = n.client.Password(); err == nil {
			err = api.VerifyBackup(tmp, pw, n.opt.DataDir)
		}
	}
	if err != nil {
		os.Remove(tmp)
		return fmt.Errorf("the copy is incomplete, the previous one stays: %w", err)
	}
	if err := os.Rename(tmp, n.path("copy.mbk")); err != nil {
		return err
	}
	var solo []string
	if b, err := base64.StdEncoding.DecodeString(res.Header.Get(tunnel.HeaderSolo)); err == nil {
		_ = json.Unmarshal(b, &solo)
	}
	n.mu.Lock()
	n.st = status{LastCopy: time.Now(), Version: res.Header.Get(tunnel.HeaderVer), Solo: solo}
	b, _ := json.Marshal(n.st)
	n.mu.Unlock()
	return os.WriteFile(n.path("state.json"), b, 0o600)
}

// promote turns the last copy into this hub's data and raises the epoch.
func (n *node) promote(ctx context.Context) error {
	pw, err := n.client.Password()
	if err != nil {
		return errors.New("this standby was never paired")
	}
	if _, err := os.Stat(n.path("copy.mbk")); err != nil {
		return errors.New("there is no copy of the hub yet")
	}
	// data from an earlier life of this machine is set aside, not overwritten
	db := filepath.Join(n.opt.DataDir, "moorage.db")
	suffix := ".before-standby-" + time.Now().Format("20060102-150405")
	if _, err := os.Stat(db); err == nil {
		for _, s := range []string{"", "-wal", "-shm"} {
			if err := os.Rename(db+s, db+suffix+s); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	for _, name := range []string{"ca", "history.git"} {
		p := filepath.Join(n.opt.DataDir, name)
		if err := os.Rename(p, p+suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	rep, err := api.RestoreAtStart(ctx, api.RestoreOptions{File: n.path("copy.mbk"), Password: pw, DataDir: n.opt.DataDir, StacksDir: n.opt.StacksDir, FromStandby: true}, n.log)
	if err != nil {
		return err
	}
	st, err := store.Open(n.opt.DataDir)
	if err != nil {
		return err
	}
	defer st.Close()
	old, _ := st.GetSetting(ctx, tunnel.SettingHubEpoch)
	epoch, _ := strconv.Atoi(old)
	epoch++
	err = errors.Join(
		st.SetSetting(ctx, tunnel.SettingHubEpoch, strconv.Itoa(epoch)),
		st.SetSetting(ctx, tunnel.SettingHubFenced, ""),
		st.SetSetting(ctx, tunnel.SettingStandby, ""),
		st.SetSetting(ctx, tunnel.SettingStandbyJob, ""),
		st.Audit(ctx, store.AuditEntry{Actor: "system", Action: "standby.promoted", Target: fmt.Sprintf("copy of %s, epoch %d, %d stacks", n.client.Primary, epoch, rep.Stacks)}),
	)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(Promoted{Primary: n.client.Primary, At: time.Now(), Epoch: epoch})
	return os.WriteFile(n.path("promoted.json"), b, 0o600)
}

var page = template.Must(template.New("p").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Title}} · Moorage</title><link rel="stylesheet" href="/standby.css"></head>
<body><main><h1>{{.Title}}</h1>{{range .Notes}}<p>{{.}}</p>{{end}}
{{if .Error}}<p class="bad" role="alert">{{.Error}}</p>{{end}}
{{if .CanPromote}}<form method="post" action="/promote">
<p><strong>Promote only when the hub is really gone.</strong> This machine becomes the hub: it starts checks, alerts and schedules and takes over the agents.</p>
{{if .Stale}}<p class="bad">The last copy is old. Everything changed since then is lost.</p>{{end}}
<label>Promote code <input name="code" type="password" required autocomplete="off"></label>
<button>Promote to hub</button></form>{{end}}
</main></body></html>`))

const css = `body{font:15px/1.5 system-ui,sans-serif;margin:0;padding:24px;background:#10161d;color:#e6edf3}
main{max-width:560px;margin:0 auto}.bad{color:#ff8f80}input,button{font:inherit;padding:8px 10px;border-radius:6px;border:1px solid #3b4756;background:#1a232d;color:inherit}
button{cursor:pointer;margin-top:8px}label{display:block}`

type view struct {
	Title      string
	Notes      []string
	Error      string
	CanPromote bool
	Stale      bool
}

func render(w http.ResponseWriter, code int, v view) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(code)
	_ = page.Execute(w, v)
}

func (n *node) view() view {
	n.mu.Lock()
	defer n.mu.Unlock()
	v := view{Title: "Standby hub", Error: n.st.Error, CanPromote: !n.st.LastCopy.IsZero(),
		Stale: time.Since(n.st.LastCopy) > 5*time.Minute,
		Notes: []string{"This is a passive copy of " + n.client.Primary + ". It runs no checks, alerts, schedules or updates."}}
	if n.st.LastCopy.IsZero() {
		v.Notes = append(v.Notes, "No copy yet.")
		return v
	}
	v.Notes = append(v.Notes, fmt.Sprintf("Last copy %s ago (%s), from Moorage %s. This standby runs %s.",
		time.Since(n.st.LastCopy).Round(time.Second), n.st.LastCopy.Format("2006-01-02 15:04 MST"), n.st.Version, n.opt.Version))
	if len(n.st.Solo) > 0 {
		v.Notes = append(v.Notes, "These agents know only one hub address and will not follow: "+strings.Join(n.st.Solo, ", ")+". Set MOORAGE_HUB to both addresses, separated by a comma.")
	}
	return v
}

func (n *node) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /standby.css", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		_, _ = io.WriteString(w, css)
	})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { render(w, http.StatusOK, n.view()) })
	mux.HandleFunc("POST /promote", func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		n.mu.Lock()
		defer n.mu.Unlock()
		select {
		case <-n.promoted:
			render(w, http.StatusConflict, view{Title: "Already promoted"})
			return
		default:
		}
		n.attempts++
		if n.attempts > 20 {
			render(w, http.StatusTooManyRequests, view{Title: "Standby hub", Error: "Too many attempts. Restart the standby to try again."})
			return
		}
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(r.PostFormValue("code"))), []byte(n.code)) != 1 {
			render(w, http.StatusForbidden, view{Title: "Standby hub", Error: "Wrong promote code. It is in the standby's log and in " + n.path("promote-code") + "."})
			return
		}
		if err := n.promote(r.Context()); err != nil {
			n.log.Error("promotion failed", "err", err)
			render(w, http.StatusInternalServerError, view{Title: "Standby hub", Error: "Promotion failed: " + err.Error()})
			return
		}
		render(w, http.StatusOK, view{Title: "Promoted", Notes: []string{"Moorage is restarting as the hub. Reload in a moment and sign in."}})
		close(n.promoted)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "this is a standby hub", http.StatusServiceUnavailable)
	})
	return mux
}

// Run is the passive standby. It returns true after a promotion: the caller restarts
// the program, which then comes up as the hub.
func Run(ctx context.Context, opt Options, log *slog.Logger) (bool, error) {
	n, err := newNode(opt, log)
	if err != nil {
		return false, err
	}
	log.Warn("standby hub: passive until promoted", "primary", n.client.Primary, "promoteCode", n.code)
	stop, err := serve(opt.Listen, n.handler(), log)
	if err != nil {
		return false, err
	}
	defer stop()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		n.mu.Lock()
		select {
		case <-n.promoted: // never copy over a promoted hub
			n.mu.Unlock()
			return true, nil
		default:
		}
		n.mu.Unlock()
		err := n.pull(ctx)
		n.mu.Lock()
		n.st.Error = ""
		if err != nil && ctx.Err() == nil {
			n.st.Error = err.Error()
			log.Warn("standby copy failed", "err", err)
		}
		n.mu.Unlock()
		select {
		case <-ctx.Done():
			return false, nil
		case <-n.promoted:
			return true, nil
		case <-t.C:
		}
	}
}

// RunFenced serves a notice and nothing else.
func RunFenced(ctx context.Context, listen, epoch string, log *slog.Logger) error {
	log.Error("this hub was replaced by a promoted standby and does nothing", "epoch", epoch)
	stop, err := serve(listen, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/standby.css" {
			w.Header().Set("Content-Type", "text/css")
			_, _ = io.WriteString(w, css)
			return
		}
		render(w, http.StatusServiceUnavailable, view{Title: "This hub was replaced", Notes: []string{
			"A standby was promoted and runs your hosts now. This machine runs no checks, alerts, schedules or updates.",
			"To use it as the new standby, start it with MOORAGE_STANDBY_OF and a standby code from the new hub."}})
	}), log)
	if err != nil {
		return err
	}
	defer stop()
	<-ctx.Done()
	return nil
}

func serve(addr string, h http.Handler, log *slog.Logger) (func(), error) {
	if addr == "" {
		return func() {}, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Warn("standby page stopped", "err", err)
		}
	}()
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}, nil
}
