// Package wasmplug runs user supplied WASI modules: JSON on stdin, JSON on stdout. A module
// gets no files, no environment and one way out, an HTTP request to an address the admin
// allowed. The sandbox is the boundary: whoever can upload a module must not get more.
package wasmplug

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
	"github.com/tetratelabs/wazero/sys"

	"moorage/internal/netguard"
)

const (
	MaxModule   = 10 << 20
	memoryPages = 512 // 32 MB
	runTimeout  = 10 * time.Second
	maxOutput   = 64 << 10
	maxRequests = 10
	maxResponse = 256 << 10
)

// Module is a stored plugin ready to run.
type Module struct {
	Wasm  []byte
	Allow []string // "host" or "host:port" the module may call
}

// Source finds an enabled module by name. The hub sets it; agents have no plugins.
var Source func(ctx context.Context, name string) (Module, error)

var (
	cache = wazero.NewCompilationCache() // compiling a module costs far more than running it
	slots = make(chan struct{}, 4)       // each run may take 32 MB
)

func newRuntime(ctx context.Context) wazero.Runtime {
	return wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().
		WithCompilationCache(cache).WithMemoryLimitPages(memoryPages).WithCloseOnContextDone(true))
}

// Check compiles a module and refuses one that could not run here.
func Check(ctx context.Context, wasm []byte) error {
	if len(wasm) > MaxModule {
		return fmt.Errorf("the module is larger than %d MB", MaxModule>>20)
	}
	r := newRuntime(ctx)
	defer r.Close(ctx)
	m, err := r.CompileModule(ctx, wasm)
	if err != nil {
		return fmt.Errorf("not a usable WebAssembly module: %w", err)
	}
	for _, f := range m.ImportedFunctions() {
		from, name, _ := f.Import()
		if from != wasi_snapshot_preview1.ModuleName && (from != "moorage" || name != "http") {
			return fmt.Errorf("the module wants %s.%s, which Moorage doesn't offer", from, name)
		}
	}
	if _, ok := m.ExportedFunctions()["_start"]; !ok {
		return errors.New("the module has no _start: build it as a WASI command")
	}
	return nil
}

// Invoke runs the enabled module of that name with input and returns what it printed.
func Invoke(ctx context.Context, name string, input any) ([]byte, error) {
	if Source == nil {
		return nil, errors.New("plugins run on the hub only")
	}
	m, err := Source(ctx, name)
	if err != nil {
		return nil, err
	}
	in, err := json.Marshal(input)
	if err != nil {
		return nil, err
	}
	return Run(ctx, m, in)
}

// capped keeps the first max bytes and drops the rest.
type capped struct {
	bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	c.Buffer.Write(p[:min(len(p), c.max-c.Len())])
	return len(p), nil
}

// Run executes the module once.
func Run(ctx context.Context, m Module, input []byte) ([]byte, error) {
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return nil, errors.New("too many plugins are running")
	}
	r := newRuntime(ctx)
	defer r.Close(context.WithoutCancel(ctx))
	wasi_snapshot_preview1.MustInstantiate(ctx, r)
	h := &caller{allow: m.Allow}
	if _, err := r.NewHostModuleBuilder("moorage").NewFunctionBuilder().WithFunc(h.http).Export("http").Instantiate(ctx); err != nil {
		return nil, err
	}
	code, err := r.CompileModule(ctx, m.Wasm)
	if err != nil {
		return nil, fmt.Errorf("the module can't be loaded: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, runTimeout)
	defer cancel()
	stdout, stderr := &capped{max: maxOutput}, &capped{max: 300}
	_, err = r.InstantiateModule(ctx, code, wazero.NewModuleConfig().
		WithStdin(bytes.NewReader(input)).WithStdout(stdout).WithStderr(stderr).
		WithSysWalltime().WithSysNanotime().WithRandSource(rand.Reader))
	var exit *sys.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, errors.New("the plugin ran out of time")
	case errors.As(err, &exit) && exit.ExitCode() == 0:
	case err != nil:
		msg, _, _ := strings.Cut(strings.TrimSpace(stderr.String()), "\n")
		if msg == "" {
			msg, _, _ = strings.Cut(err.Error(), "\n")
		}
		return nil, fmt.Errorf("the plugin failed: %s", msg)
	}
	return stdout.Bytes(), nil
}

// ---- the one host function -------------------------------------------------

type caller struct {
	allow []string
	n     int
}

type request struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

type response struct {
	Status int    `json:"status,omitempty"`
	Body   string `json:"body,omitempty"`
	Error  string `json:"error,omitempty"`
}

// http reads a request from the module's memory and writes the answer back. It returns the
// number of bytes written, or -1 when the buffers are unusable.
func (c *caller) http(ctx context.Context, mod api.Module, reqPtr, reqLen, resPtr, resCap uint32) int32 {
	raw, ok := mod.Memory().Read(reqPtr, reqLen)
	if !ok {
		return -1
	}
	var req request
	var res response
	if err := json.Unmarshal(raw, &req); err != nil {
		res.Error = "the request is not JSON"
	} else {
		res = c.do(ctx, req)
	}
	out, _ := json.Marshal(res)
	for len(out) > int(resCap) && res.Body != "" { // shorten the body until the answer fits
		res.Body = res.Body[:len(res.Body)/2]
		out, _ = json.Marshal(res)
	}
	if len(out) > int(resCap) || !mod.Memory().Write(resPtr, out) {
		return -1
	}
	return int32(len(out))
}

// Allowed reports whether the admin's list covers the address.
func Allowed(allow []string, u *url.URL) bool {
	host, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	for _, a := range allow {
		a = strings.ToLower(strings.TrimSpace(a))
		if h, p, err := net.SplitHostPort(a); err == nil {
			if h == host && p == port {
				return true
			}
		} else if strings.Trim(a, "[]") == host {
			return true
		}
	}
	return false
}

var client = &http.Client{
	// no proxy: it would connect for us, past netguard
	Transport:     &http.Transport{DialContext: netguard.DialContext(5*time.Second, false), DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (c *caller) do(ctx context.Context, r request) response {
	if c.n++; c.n > maxRequests {
		return response{Error: "too many requests in one run"}
	}
	u, err := url.Parse(r.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return response{Error: "only http and https URLs"}
	}
	if !Allowed(c.allow, u) {
		return response{Error: u.Host + " is not on this plugin's list of allowed addresses"}
	}
	req, err := http.NewRequestWithContext(ctx, r.Method, r.URL, strings.NewReader(r.Body))
	if err != nil {
		return response{Error: "the request is not valid"}
	}
	for k, v := range r.Headers {
		req.Header.Set(k, v)
	}
	res, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err // the URL may hold a secret
		}
		return response{Error: err.Error()}
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, maxResponse))
	return response{Status: res.StatusCode, Body: string(body)}
}
