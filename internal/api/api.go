// Package api serves the JSON/WebSocket API and the embedded web UI.
package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"moorage/internal/auth"
	"moorage/internal/config"
	"moorage/internal/convert"
	"moorage/internal/deps"
	"moorage/internal/engine"
	"moorage/internal/gitsync"
	"moorage/internal/hamqtt"
	"moorage/internal/host"
	"moorage/internal/imagefind"
	"moorage/internal/incident"
	"moorage/internal/lint"
	"moorage/internal/metrics"
	"moorage/internal/monitor"
	"moorage/internal/notify"
	"moorage/internal/selfupdate"
	"moorage/internal/snapshot"
	"moorage/internal/sso"
	"moorage/internal/status"
	"moorage/internal/store"
	"moorage/internal/templates"
	"moorage/internal/tunnel"
	"moorage/internal/updater"
	"moorage/internal/wasmplug"
	"moorage/internal/web"
	"moorage/internal/webpush"
)

const cookieName = "moorage_session"

// csrfHeader must be present on every state-changing request. Browsers can't add
// custom headers cross-site without a CORS preflight, which Moorage never allows.
const csrfHeader = "X-Moorage"

// Server wires the HTTP layer.
type Server struct {
	metricPrev map[string]*hostCounters // sampler goroutine only
	reach      sync.Map                 // link URL -> reachEntry
	mcpSubs    *mcpSessions
	cfg        config.Config
	auth       *auth.Service
	store      *store.Store
	reg        *host.Registry
	hub        *tunnel.Hub // nil when the agent port is off
	mon        *monitor.Monitor
	upd        *updater.Updater
	rollbackV  *incident.RollbackVerify // M18A: rollback & verify
	status     *status.Service
	metrics    *metrics.Collector
	deps       *deps.Service
	tpl        *templates.Service
	finder     *imagefind.Finder
	finderOnce sync.Once
	sysUpd     *selfupdate.Service
	oidcMu     sync.RWMutex
	oidc       *sso.OIDC
	proxy      *sso.Proxy
	log        *slog.Logger
	version    string
	bootID     string

	termSem chan struct{}
	termCfg TerminalLimits
	termWG  sync.WaitGroup // open terminal handlers, so shutdown can close their audit rows
	tickets termTickets    // one-time terminal tickets (wslive.go)
	live    liveConns      // open WebSockets, closed when their sign-in is revoked (wslive.go)

	routes []string // registered route patterns, for the audit mapping test

	importOnce sync.Once
	importSt   *importState // uploaded backups waiting for confirmation (backup.go)

	push *webpush.Service

	// coolify syncs Coolify resources for the coolify-integration add-on (coolifyhub.go).
	coolify *coolifyHub

	autoRestart *autoRestarter

	// snapshot publishes static status page copies (status-snapshot add-on, M18D);
	// it runs only after StartStatusSnapshot, never in demo mode.
	snapshot        *snapshot.Publisher
	snapshotRunning atomic.Bool

	// ha publishes Home Assistant MQTT discovery entities (M23#16);
	// it runs only after StartHomeAssistant, never in demo mode.
	ha        *hamqtt.Publisher
	haRunning atomic.Bool

	startWarnMu sync.Mutex
	startWarns  []string
}

// TerminalLimits allows overriding terminal timeouts and concurrency limits in tests.
type TerminalLimits struct {
	MaxConcurrent  int
	IdleTimeout    time.Duration
	HardLimit      time.Duration
	RevokeCheckInt time.Duration
	HubCtx         context.Context
}

// New creates the API server.
func New(cfg config.Config, a *auth.Service, st *store.Store, reg *host.Registry, hub *tunnel.Hub, mon *monitor.Monitor, log *slog.Logger, version string) *Server {
	s := &Server{
		mcpSubs: newMCPSessions(),
		cfg:     cfg, auth: a, store: st, reg: reg, hub: hub, mon: mon,
		upd:     updater.New(st, reg, mon, log, cfg.PublicURL),
		status:  status.New(st, mon, cfg.PublicURL),
		metrics: metrics.New(st, reg, mon, version),
		deps:    deps.New(st, reg, log),
		tpl:     templates.New(st, cfg.TemplatesDir, log),
		oidc:    sso.NewOIDC(cfg.OIDC, cfg.PublicURL, log, sso.Options{}),
		proxy:   sso.NewProxy(cfg.Proxy),
		log:     log,
		version: version,
		bootID:  newBootID(),
		termSem: make(chan struct{}, 4),
		termCfg: TerminalLimits{
			MaxConcurrent:  4,
			IdleTimeout:    15 * time.Minute,
			HardLimit:      8 * time.Hour,
			RevokeCheckInt: 30 * time.Second,
		},
	}
	if st != nil {
		wasmplug.Source = s.pluginSource
	}
	if mon != nil {
		s.rollbackV = mon.RollbackVerify()
		mon.LikelyCause = s.likelyCause
		s.upd.SetSender(func(ctx context.Context, ch store.Channel, msg notify.Message) error {
			return mon.Deliver(ctx, ch, msg, false)
		})
	}
	s.snapshot = s.newSnapshotPublisher()
	s.ha = s.newHomeAssistantPublisher()
	if mon != nil && s.upd != nil {
		mon.OnStackDown = s.upd.HandleStackCheckDown
	}
	if s.upd != nil {
		s.upd.BeforeUpdate = func(ctx context.Context, hostID, stack string) error {
			_, _, err := s.SnapshotBeforeUpdate(ctx, hostID, stack)
			return err
		}
		s.upd.TagSnapshot = func(ctx context.Context, hostID, stack string) error {
			_, err := s.updateSnapshot(ctx, hostID, stack, s.loadSnapshotSettings(ctx, hostID, stack))
			return err
		}
	}
	if s.upd != nil {
		s.upd.Strategy = func(ctx context.Context, hostID, stack string) string {
			v, _ := st.StackStrategy(ctx, hostID, stack)
			return v
		}
	}
	s.push = webpush.New(st, log, cfg.PublicURL)
	if mon != nil {
		mon.Push = s.push.Broadcast
	}
	if s.upd != nil {
		s.upd.Push = s.push.Broadcast
	}
	if st != nil {
		ctx := context.Background()
		if sp := s.effectiveStatusPublicURL(ctx); sp != "" && s.status != nil {
			s.status.SetStatusPublicURL(sp)
		}
		if !cfg.OIDC.Configured() {
			if oidcCfg, _ := s.effectiveOIDCConfig(ctx); oidcCfg.Configured() {
				s.oidc = sso.NewOIDC(oidcCfg, s.effectivePublicURL(ctx), log, sso.Options{})
			}
		}
	}
	s.autoRestart = newAutoRestarter(s)
	s.initNotifyIdentity()
	if len(cfg.StartWarnings) > 0 {
		s.startWarns = append([]string(nil), cfg.StartWarnings...)
	}
	return s
}

// AddStartWarning records a non-fatal startup warning for diagnostics and nav-summary (M22).
func (s *Server) AddStartWarning(msg string) {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		return
	}
	s.startWarnMu.Lock()
	defer s.startWarnMu.Unlock()
	for _, existing := range s.startWarns {
		if existing == msg {
			return
		}
	}
	s.startWarns = append(s.startWarns, msg)
}

func (s *Server) startWarnings() []string {
	s.startWarnMu.Lock()
	defer s.startWarnMu.Unlock()
	if len(s.startWarns) == 0 {
		return nil
	}
	return append([]string(nil), s.startWarns...)
}

// StartAutoRestart runs the dependency auto-restart watcher in the background.
func (s *Server) StartAutoRestart(ctx context.Context) {
	if s.autoRestart != nil {
		go s.autoRestart.run(ctx)
	}
}

// StackEventHook forwards stack events from the monitor to dependency detection and
// auto-restart (auto-updates emit "update" once finished; manual ops notify via watchOp).
func (s *Server) StackEventHook(hostID, stack, kind string) {
	if s.deps != nil {
		s.deps.StackEvent(hostID, stack, kind)
	}
	if s.autoRestart != nil && kind == "update" {
		s.autoRestart.StackEvent(hostID, stack, kind)
	}
}

// SetTerminalLimits overrides terminal timeouts and concurrency limits (used in tests).
func (s *Server) SetTerminalLimits(lim TerminalLimits) {
	if lim.MaxConcurrent <= 0 {
		lim.MaxConcurrent = 4
	}
	if lim.IdleTimeout <= 0 {
		lim.IdleTimeout = 15 * time.Minute
	}
	if lim.HardLimit <= 0 {
		lim.HardLimit = 8 * time.Hour
	}
	if lim.RevokeCheckInt <= 0 {
		lim.RevokeCheckInt = 30 * time.Second
	}
	s.termCfg = lim
	s.termSem = make(chan struct{}, lim.MaxConcurrent)
}

// SetHubContext ends open terminals (reason hub-stopped) when ctx is cancelled.
func (s *Server) SetHubContext(ctx context.Context) {
	s.termCfg.HubCtx = ctx
	s.metrics.SetContext(ctx)
}

// Metrics exposes the Prometheus collector (e.g. for test timing overrides).
func (s *Server) Metrics() *metrics.Collector {
	return s.metrics
}

// WaitTerminals waits until open terminals have ended and written their audit rows, or ctx ends.
func (s *Server) WaitTerminals(ctx context.Context) {
	done := make(chan struct{})
	go func() {
		s.termWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

// Updater exposes the image updater service.
func (s *Server) Updater() *updater.Updater {
	return s.upd
}

// SetSelfUpdate wires the Moorage self-update coordinator into the API server.
func (s *Server) SetSelfUpdate(su *selfupdate.Service) {
	s.sysUpd = su
	if s.upd != nil && su != nil {
		// M19C: a newer image of Moorage's own stack re-checks releases (at most hourly),
		// so the image row and Moorage updates show the same thing.
		var mu sync.Mutex
		var last time.Time
		s.upd.OnSelfImagePending = func(string) {
			mu.Lock()
			if time.Since(last) < time.Hour {
				mu.Unlock()
				return
			}
			last = time.Now()
			mu.Unlock()
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				if _, err := su.CheckNow(ctx); err != nil {
					s.log.Debug("release check after a new Moorage image", "err", err)
				}
			}()
		}
	}
}

// StatusHandler returns an HTTP handler that serves only public status pages
// (by path and by custom domain), never the admin UI or API. Used for MOORAGE_STATUS_LISTEN.
func (s *Server) StatusHandler() http.Handler {
	return s.status.Handler()
}

// StatusService exposes the status service (e.g. for test clock/TTL injection).
func (s *Server) StatusService() *status.Service {
	return s.status
}

type ctxKey struct{}
type localCLIKey struct{}

// SocketHandler returns an HTTP handler for the local Unix domain socket (0600).
// Every request arriving on the local socket is authenticated as admin "cli:local".
func (s *Server) SocketHandler() http.Handler {
	h := s.Handler()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(csrfHeader) == "" {
			r.Header.Set(csrfHeader, "1")
		}
		h.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), localCLIKey{}, true)))
	})
}

// WidgetSocketHandler returns a strictly read-only HTTP handler for MOORAGE_WIDGET_SOCKET
// (e.g. for Deck). It exposes ONLY GET /api/integrations/summary and rejects all other paths.
func (s *Server) WidgetSocketHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path != "/api/integrations/summary" {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		s.serveIntegrationsSummary(w, r)
	})
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler {
	mux := &routeMux{ServeMux: http.NewServeMux()}

	// public
	mux.HandleFunc("GET /api/session", s.session)
	mux.HandleFunc("POST /api/setup/start", s.setupStart)
	mux.HandleFunc("POST /api/setup/finish", s.setupFinish)
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/login/passkey/options", s.passkeyLoginOptions)
	mux.HandleFunc("POST /api/login/passkey", s.passkeyLogin)
	mux.HandleFunc("POST /api/logout", s.revokes(s.logout))
	mux.HandleFunc("POST /api/invite/inspect", s.inviteInspect)
	mux.HandleFunc("POST /api/invite/start", s.inviteStart)
	mux.HandleFunc("POST /api/invite/finish", s.revokes(s.inviteFinish))
	mux.HandleFunc("GET /api/auth/oidc/start", s.oidcStart)
	mux.HandleFunc("GET "+sso.CallbackPath, s.oidcCallback)

	// signed in
	mux.Handle("GET /api/hosts", s.user(s.listHosts))
	mux.Handle("GET /api/hosts/{host}/info", s.user(s.hostInfo))
	mux.Handle("GET /api/hosts/{host}/stacks", s.user(s.listStacks))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}", s.user(s.getStack))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/stats", s.user(s.stackStats))
	mux.Handle("GET /api/hosts/{host}/metrics", s.user(s.metricSeries))
	mux.Handle("GET /api/hosts/{host}/metrics/stacks", s.user(s.stacksMemory))
	mux.Handle("GET /api/trials", s.user(s.listTrials))
	mux.Handle("GET /api/hosts/{host}/proxy", s.user(s.getProxy))
	mux.Handle("PUT /api/hosts/{host}/proxy", s.admin(s.putProxy))
	mux.Handle("DELETE /api/hosts/{host}/proxy", s.admin(s.deleteProxy))
	mux.Handle("GET /api/hosts/{host}/proxy/cert", s.user(s.getProxyCert))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/domain", s.admin(s.setStackDomain))
	mux.Handle("PUT /api/hosts/{host}/tunnel", s.admin(s.putTunnel))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/move", s.admin(s.moveStack))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/move", s.user(s.moveState))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/move/cleanup", s.admin(s.moveCleanup))
	mux.Handle("POST /api/hosts/{host}/git/inspect", s.admin(s.inspectGit))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/git", s.user(s.getGitLink))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/git", s.admin(s.putGitLink))
	mux.Handle("DELETE /api/hosts/{host}/stacks/{name}/git", s.admin(s.detachGit))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/git/{action}", s.admin(s.gitAction))
	mux.Handle("DELETE /api/hosts/{host}/tunnel", s.admin(s.deleteTunnel))
	mux.Handle("POST /api/hosts/{host}/tunnel/public", s.admin(s.setTunnelPublic))
	mux.Handle("POST /api/hosts/{host}/trials/{name}/keep", s.admin(s.keepTrial))
	mux.Handle("POST /api/hosts/{host}/trials/{name}/remove", s.admin(s.removeTrial))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/history", s.user(s.history))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/history/{hash}", s.user(s.stackVersion))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/timeline", s.user(s.stackTimeline))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/validate", s.user(s.validate))
	mux.Handle("POST /api/hosts/{host}/stacks/zip", s.admin(s.uploadStackZip))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/lint/fix", s.user(s.lintFix))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/env/extract", s.user(s.extractEnv))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/strategy", s.user(s.getStackStrategy))
	mux.Handle("GET /api/hosts/{host}/ws/logs", s.user(s.wsLogs))
	mux.Handle("GET /api/hosts/{host}/logs/history", s.user(s.logsHistory))
	mux.Handle("GET /api/hosts/{host}/logs/download", s.user(s.logsDownload))
	mux.Handle("GET /api/hosts/{host}/ws/ops/{id}", s.user(s.wsOp))
	mux.Handle("POST /api/convert", s.user(s.convert))
	mux.Handle("POST /api/image-lookup", s.admin(s.imageLookup))
	mux.Handle("GET /api/checks", s.user(s.listChecks))
	mux.Handle("GET /api/reports/sla", s.user(s.slaReport))
	mux.Handle("GET /api/reports/sla/schedule", s.admin(s.slaSchedule))
	mux.Handle("GET /api/checks/{id}", s.user(s.getCheck))
	mux.Handle("GET /api/checks/{id}/incidents/{incidentId}/timeline", s.user(s.getIncidentTimeline))
	mux.Handle("GET /api/checks/{id}/incidents/{incidentId}/rollback-options", s.user(s.getRollbackOptions))
	mux.Handle("GET /api/checks/{id}/incidents/{incidentId}/rollback-state", s.user(s.getIncidentRollbackState))
	mux.Handle("POST /api/checks/{id}/incidents/{incidentId}/rollback", s.admin(s.postIncidentRollback))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/health", s.user(s.stackHealth))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/problems", s.user(s.getStackProblems))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/setup-code", s.admin(s.getStackSetupCode))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/setup-code/done", s.admin(s.doneStackSetupCode))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/snapshots", s.user(s.listSnapshots))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/snapshots/plan", s.admin(s.snapshotPlan))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/snapshots", s.admin(s.createSnapshot))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/snapshots/settings", s.admin(s.putSnapshotSettings))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/snapshots/{id}/preview", s.admin(s.snapshotPreview))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/snapshots/{id}/download", s.admin(s.downloadSnapshot))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/snapshots/{id}/restore", s.admin(s.restoreSnapshot))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/snapshots/{id}/pin", s.admin(s.pinSnapshot))
	mux.Handle("DELETE /api/hosts/{host}/stacks/{name}/snapshots/{id}", s.admin(s.deleteSnapshot))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/problems/ignored", s.admin(s.putProblemIgnored))
	mux.Handle("GET /api/status-pages", s.user(s.listStatusPages))
	mux.Handle("GET /api/status-pages/{id}", s.user(s.getStatusPage))
	mux.Handle("GET /api/status-pages/{id}/preview", s.user(s.previewStatusPage))
	mux.Handle("GET /api/updates", s.user(s.listUpdates))
	mux.Handle("GET /api/nav-summary", s.user(s.navSummary))
	mux.Handle("GET /api/hosts/{host}/containers", s.user(s.listContainers))
	mux.Handle("GET /api/hosts/{host}/ports", s.user(s.listHostPorts))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/images", s.user(s.getStackImages))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/maintenance", s.user(s.stackMaintenance))
	mux.Handle("GET /api/maintenance", s.user(s.listMaintenance))
	mux.Handle("GET /api/maintenance/{id}", s.user(s.getMaintenance))
	mux.Handle("GET /api/deps", s.user(s.allDeps))
	mux.Handle("GET /api/hosts/{host}/deps", s.user(s.hostDeps))
	mux.Handle("GET /api/templates", s.user(s.listTemplates))
	mux.Handle("GET /api/templates/{source}/{id}", s.user(s.getTemplate))
	mux.Handle("GET /api/sister-links", s.user(s.sisterLinks))
	mux.Handle("GET /api/coolify/names", s.user(s.coolifyNames))
	mux.Handle("GET /api/settings/shared-vars", s.user(s.listSharedVars))
	mux.Handle("GET /api/account", s.user(s.getAccount))
	mux.Handle("PUT /api/account/preferences", s.user(s.setAccountPreferences))
	mux.Handle("PUT /api/account/password", s.user(s.revokes(s.changePassword)))
	mux.Handle("POST /api/account/totp/start", s.user(s.totpStart))
	mux.Handle("PUT /api/account/totp", s.user(s.revokes(s.totpFinish)))
	mux.Handle("POST /api/account/passkeys/start", s.user(s.passkeyRegisterStart))
	mux.Handle("POST /api/account/passkeys", s.user(s.passkeyRegisterFinish))
	mux.Handle("PUT /api/account/passkeys/{id}", s.user(s.passkeyUpdate))
	mux.Handle("DELETE /api/account/passkeys/{id}", s.user(s.passkeyDelete))
	mux.Handle("DELETE /api/account/sessions", s.user(s.revokes(s.revokeOtherSessions)))
	mux.Handle("DELETE /api/account/sessions/{id}", s.user(s.revokes(s.revokeOwnSession)))

	// admin only
	mux.Handle("POST /api/hosts/{host}/stacks", s.admin(s.createStack))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}", s.admin(s.updateStack))
	mux.Handle("DELETE /api/hosts/{host}/stacks/{name}", s.admin(s.deleteStack))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/self-apply", s.admin(s.selfApply))
	mux.Handle("GET /api/self-image-key", s.admin(s.getSelfImageKey))
	mux.Handle("GET /api/history-backup", s.admin(s.getHistoryBackup))
	mux.Handle("PUT /api/history-backup", s.admin(s.putHistoryBackup))
	mux.Handle("POST /api/history-backup/push", s.admin(s.pushHistoryBackup))
	mux.Handle("PUT /api/self-image-key", s.admin(s.putSelfImageKey))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/links", s.admin(s.putStackLinks))
	mux.Handle("GET /api/hosts/{host}/service-links", s.user(s.hostServiceLinks))
	mux.Handle("GET /api/hosts/{host}/containers/{id}/problems", s.user(s.standaloneProblems))
	mux.Handle("GET /api/problems", s.user(s.problemsSummaryHandler))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/files", s.user(s.listStackFiles))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/files/content", s.admin(s.readStackFile)) // config files may hold secrets
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/zip", s.admin(s.downloadStackZip))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/files/content", s.admin(s.writeStackFile))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/files/versions", s.admin(s.stackFileVersions))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/files/versions/{id}", s.admin(s.stackFileVersion))
	mux.Handle("GET /api/hosts/{host}/tailscale/serve", s.admin(s.tailscaleStatus))
	mux.Handle("POST /api/hosts/{host}/tailscale/serve", s.admin(s.tailscaleServe))
	mux.Handle("DELETE /api/hosts/{host}/tailscale/serve/{port}", s.admin(s.tailscaleStop))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/ports/fix", s.admin(s.fixStackPorts))
	mux.Handle("PUT /api/hosts/{host}/ports/hidden", s.admin(s.hidePort))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/move-to-addons", s.admin(s.moveStackToAddons))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/actions/{action}", s.admin(s.runAction))
	mux.Handle("POST /api/hosts/{host}/coolify/{uuid}/actions/{action}", s.admin(s.coolifyAction))
	mux.Handle("GET /api/hosts/{host}/coolify/{uuid}/deployments", s.user(s.coolifyDeployments))
	mux.Handle("GET /api/hosts/{host}/coolify/{uuid}/envs", s.admin(s.coolifyGetEnvs))
	mux.Handle("PUT /api/hosts/{host}/coolify/{uuid}/envs", s.admin(s.coolifyPutEnvs))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/strategy", s.admin(s.putStackStrategy))
	mux.Handle("POST /api/hosts/{host}/containers/{id}/actions/{action}", s.admin(s.containerAction))
	mux.Handle("POST /api/hosts/{host}/external/{name}/actions/{action}", s.admin(s.externalAction))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/restore", s.admin(s.restore))
	mux.Handle("POST /api/agents", s.admin(s.addAgent))
	mux.Handle("GET /api/agents/ssh-key", s.admin(s.getSSHKey))
	mux.Handle("POST /api/agents/ssh-key", s.admin(s.createSSHKey))
	mux.Handle("DELETE /api/agents/ssh-key", s.admin(s.deleteSSHKey))
	mux.Handle("POST /api/agents/ssh-install", s.admin(s.startSSHInstall))
	mux.Handle("GET /api/agents/ssh-install/{id}", s.admin(s.sshInstallStatus))
	mux.Handle("GET /api/agents/join-tokens", s.admin(s.listJoinTokens))
	mux.Handle("DELETE /api/agents/join-tokens/{id}", s.admin(s.cancelJoinToken))
	mux.Handle("PATCH /api/hosts/{host}", s.admin(s.renameHost))
	mux.Handle("GET /api/hosts/{host}/addresses", s.user(s.getHostAddresses))
	mux.Handle("PUT /api/hosts/{host}/addresses", s.admin(s.putHostAddresses))
	mux.Handle("DELETE /api/hosts/{host}", s.admin(s.removeHost))
	mux.Handle("POST /api/checks", s.admin(s.saveCheck))
	mux.Handle("PUT /api/reports/sla/schedule", s.admin(s.saveSLASchedule))
	mux.Handle("POST /api/checks/test", s.admin(s.testCheck))
	mux.Handle("POST /api/checks/{id}/rotate-token", s.admin(s.rotatePushToken))
	mux.Handle("GET /api/tls-cas", s.user(s.listCAs))
	mux.Handle("POST /api/tls-cas", s.admin(s.addCA))
	mux.Handle("DELETE /api/tls-cas/{id}", s.admin(s.deleteCA))
	mux.Handle("PUT /api/checks/{id}", s.admin(s.saveCheck))
	mux.Handle("DELETE /api/checks/{id}", s.admin(s.deleteCheck))
	mux.Handle("GET /api/standby", s.admin(s.getStandby))
	mux.Handle("POST /api/standby/code", s.admin(s.newStandbyCode))
	mux.Handle("DELETE /api/standby", s.admin(s.removeStandby))
	mux.Handle("GET /api/plugins", s.admin(s.listPlugins))
	mux.Handle("POST /api/plugins", s.admin(s.uploadPlugin))
	mux.Handle("PUT /api/plugins/{name}", s.admin(s.savePlugin))
	mux.Handle("DELETE /api/plugins/{name}", s.admin(s.deletePlugin))
	mux.Handle("GET /api/channels", s.admin(s.listChannels))
	mux.Handle("GET /api/channels/deliveries", s.admin(s.listDeliveries))
	mux.Handle("POST /api/channels", s.admin(s.saveChannel))
	mux.Handle("POST /api/channels/test", s.admin(s.testChannel))
	mux.Handle("POST /api/channels/preview", s.admin(s.previewNotification))
	mux.Handle("GET /api/notifications/settings", s.admin(s.getNotifySettings))
	mux.Handle("PUT /api/notifications/settings", s.admin(s.putNotifySettings))
	mux.Handle("GET /api/notifications/logo", s.admin(s.notifyLogo))
	mux.Handle("PUT /api/channels/{id}", s.admin(s.saveChannel))
	mux.Handle("DELETE /api/channels/{id}", s.admin(s.deleteChannel))
	mux.Handle("GET /api/watchdog", s.admin(s.getWatchdog))
	mux.Handle("PUT /api/watchdog", s.admin(s.saveWatchdog))
	mux.Handle("POST /api/watchdog/maintenance", s.admin(s.watchdogMaintenance))
	mux.Handle("POST /api/watchdog/test", s.admin(s.testWatchdog))
	mux.Handle("POST /api/status-pages", s.admin(s.saveStatusPage))
	mux.Handle("POST /api/status-pages/preview", s.admin(s.previewDraft))
	mux.Handle("PUT /api/status-pages/{id}", s.admin(s.saveStatusPage))
	mux.Handle("DELETE /api/status-pages/{id}", s.admin(s.deleteStatusPage))
	mux.Handle("PUT /api/updates/settings", s.admin(s.saveUpdateSettings))
	mux.Handle("POST /api/updates/check", s.admin(s.checkUpdatesNow))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/images/policy", s.admin(s.saveStackImagePolicy))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/images/check", s.admin(s.checkStackImagesNow))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/images/update", s.admin(s.updateStackImagesNow))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/images/change-tag", s.admin(s.changeStackImageTag))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/images/rollback", s.admin(s.rollbackStackImages))
	// Terminal upgrades sign in with a one-time ticket from POST /api/terminal/ticket
	// (wslive.go), not with the cookie; the Origin check still applies.
	mux.Handle("POST /api/terminal/ticket", s.admin(s.terminalTicket))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/terminal", s.ticketed(s.wsTerminal))
	mux.Handle("GET /api/hosts/{host}/containers/{id}/terminal", s.ticketed(s.wsContainerTerminal))
	mux.Handle("GET /api/hosts/{host}/ws/host-terminal", s.ticketed(s.wsHostTerminal))
	mux.Handle("GET /api/hosts/{host}/stacks/{name}/terminal/sessions", s.admin(s.listStackTerminals))
	mux.Handle("GET /api/terminal/sessions", s.admin(s.listTerminalSessions))
	mux.Handle("GET /api/audit", s.admin(s.listAudit))
	mux.Handle("GET /api/system/updates", s.admin(s.systemUpdates))
	mux.Handle("POST /api/system/updates/check", s.admin(s.checkSystemUpdates))
	mux.Handle("POST /api/system/updates/apply", s.admin(s.applySystemUpdates))
	mux.Handle("POST /api/system/updates/{node}/rollback", s.admin(s.rollbackSystemUpdate))
	mux.Handle("POST /api/maintenance", s.admin(s.saveMaintenance))
	mux.Handle("PUT /api/maintenance/{id}", s.admin(s.saveMaintenance))
	mux.Handle("DELETE /api/maintenance/{id}", s.admin(s.deleteMaintenance))
	mux.Handle("POST /api/hosts/{host}/deps/detect", s.admin(s.detectDeps))
	mux.Handle("POST /api/hosts/{host}/stacks/{name}/deps", s.admin(s.addDep))
	mux.Handle("DELETE /api/hosts/{host}/stacks/{name}/deps/{id}", s.admin(s.removeDep))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/deps/{id}/ignored", s.admin(s.ignoreDep))
	mux.Handle("PUT /api/hosts/{host}/stacks/{name}/deps/{id}/auto-restart", s.admin(s.setDepAutoRestart))
	mux.Handle("POST /api/templates/render", s.admin(s.renderTemplate))
	mux.Handle("POST /api/hosts/{host}/template-sets/check", s.admin(s.checkTemplateSet))
	mux.Handle("GET /api/templates/sources", s.admin(s.listTemplateSources))
	mux.Handle("POST /api/templates/sources", s.admin(s.addTemplateSource))
	mux.Handle("PUT /api/templates/sources/{id}", s.admin(s.updateTemplateSource))
	mux.Handle("DELETE /api/templates/sources/{id}", s.admin(s.deleteTemplateSource))
	mux.Handle("POST /api/templates/sources/{id}/refresh", s.admin(s.refreshTemplateSource))
	mux.Handle("GET /api/users", s.admin(s.listUsers))
	mux.Handle("GET /api/tokens", s.admin(s.listAPITokens))
	mux.Handle("POST /api/tokens", s.admin(s.createAPIToken))
	mux.Handle("DELETE /api/tokens/{id}", s.admin(s.revokes(s.deleteAPIToken)))
	mux.Handle("GET /api/addons", s.admin(s.listAddons))
	mux.Handle("POST /api/addons/install", s.admin(s.installAddon))
	mux.Handle("GET /api/hosts/{host}/addons/restic-snapshots", s.admin(s.getResticSnapshots))
	mux.Handle("PUT /api/hosts/{host}/addons/restic-snapshots", s.admin(s.putResticSnapshots))
	mux.Handle("POST /api/addons/custom", s.admin(s.createCustomAddon))
	mux.Handle("GET /api/addons/custom/{id}", s.admin(s.getCustomAddon))
	mux.Handle("PUT /api/addons/custom/{id}", s.admin(s.updateCustomAddon))
	mux.Handle("PUT /api/addons/{id}", s.admin(s.setAddon))
	mux.Handle("DELETE /api/addons/{id}", s.admin(s.uninstallAddon))
	mux.Handle("GET /api/addons/sources", s.admin(s.listAddonSources))
	mux.Handle("POST /api/addons/sources", s.admin(s.addAddonSource))
	mux.Handle("PUT /api/addons/sources/{id}", s.admin(s.updateAddonSource))
	mux.Handle("DELETE /api/addons/sources/{id}", s.admin(s.deleteAddonSource))
	mux.Handle("POST /api/addons/sources/{id}/refresh", s.admin(s.refreshAddonSource))
	mux.Handle("GET /api/addons/prometheus-grafana/dashboard", s.admin(s.promDashboardJSON))
	mux.Handle("POST /api/addons/prometheus-grafana/push", s.admin(s.pushGrafanaDashboard))
	mux.Handle("GET /api/addons/prometheus-grafana/scrape", s.admin(s.promScrapeConfig))
	mux.Handle("GET /api/addons/prometheus-grafana/homelab", s.admin(s.promHomelabSnippets))
	mux.Handle("GET /api/addons/scheduler/tasks", s.admin(s.listSchedulerTasks))
	mux.Handle("POST /api/addons/scheduler/tasks", s.admin(s.saveSchedulerTask))
	mux.Handle("PUT /api/addons/scheduler/tasks/{id}", s.admin(s.saveSchedulerTask))
	mux.Handle("DELETE /api/addons/scheduler/tasks/{id}", s.admin(s.deleteSchedulerTask))
	mux.Handle("POST /api/addons/scheduler/tasks/{id}/run", s.admin(s.runSchedulerTaskNow))
	mux.Handle("GET /api/addons/socket-proxy/scan", s.admin(s.scanSocketProxy))
	mux.Handle("GET /api/addons/status-snapshot/config", s.admin(s.getStatusSnapshot))
	mux.Handle("GET /api/addons/assistant/settings", s.admin(s.getAssistantSettings))
	mux.Handle("PUT /api/addons/assistant/settings", s.admin(s.putAssistantSettings))
	mux.Handle("GET /api/assistant/status", s.user(s.assistantStatus))
	mux.Handle("GET /api/self-apply/notices", s.admin(s.selfApplyNotices))
	mux.Handle("POST /api/hosts/{host}/self-apply/ack", s.admin(s.ackSelfApply))
	mux.Handle("GET /api/hosts/{host}/self-apply/log", s.admin(s.selfApplyLog))
	mux.Handle("POST "+assistantChatPath, s.user(s.assistantChat))
	mux.Handle("GET /api/assistant/commands", s.user(s.listAssistantCommands))
	mux.Handle("PUT /api/assistant/commands/{name}", s.user(s.putAssistantCommand))
	mux.Handle("DELETE /api/assistant/commands/{name}", s.user(s.deleteAssistantCommand))
	mux.Handle("GET /api/assistant/memory", s.user(s.listAssistantMemory))
	mux.Handle("POST /api/assistant/memory", s.user(s.createAssistantMemory))
	mux.Handle("PUT /api/assistant/memory/mode", s.user(s.putAssistantMemoryMode))
	mux.Handle("PUT /api/assistant/memory/{id}", s.user(s.updateAssistantMemory))
	mux.Handle("DELETE /api/assistant/memory/{id}", s.user(s.deleteAssistantMemory))
	mux.Handle("DELETE /api/assistant/memory", s.user(s.clearAssistantMemory))
	mux.Handle("GET /api/assistant/chats", s.user(s.listAssistantChats))
	mux.Handle("POST /api/assistant/chats", s.user(s.saveAssistantChat))
	mux.Handle("GET /api/assistant/chats/{id}", s.user(s.getAssistantChat))
	mux.Handle("PUT /api/assistant/chats/{id}", s.user(s.saveAssistantChat))
	mux.Handle("DELETE /api/assistant/chats/{id}", s.user(s.deleteAssistantChat))
	mux.Handle("DELETE /api/assistant/chats", s.user(s.clearAssistantChats))
	mux.Handle("POST /api/addons/assistant/models", s.admin(s.assistantModels))
	mux.Handle("POST /api/addons/assistant/test", s.admin(s.assistantTest))
	mux.Handle("POST /api/assistant/actions/{id}/apply", s.admin(s.assistantApply))
	mux.Handle("POST /api/assistant/actions/{id}/reject", s.admin(s.assistantReject))
	mux.Handle("PUT /api/addons/status-snapshot/config", s.admin(s.putStatusSnapshot))
	mux.Handle("POST /api/addons/status-snapshot/test", s.admin(s.testStatusSnapshot))
	mux.Handle("POST /api/addons/status-snapshot/publish", s.admin(s.publishStatusSnapshot))
	mux.Handle("GET /api/addons/home-assistant", s.admin(s.getHomeAssistant))
	mux.Handle("PUT /api/addons/home-assistant", s.admin(s.putHomeAssistant))
	mux.Handle("POST /api/addons/home-assistant/test", s.admin(s.testHomeAssistant))
	mux.Handle("POST /api/addons/home-assistant/publish", s.admin(s.publishHomeAssistant))
	mux.Handle("GET /api/addons/home-assistant/approvals", s.admin(s.listHAApprovals))
	mux.Handle("POST /api/addons/home-assistant/approvals/{id}/approve", s.admin(s.decideHAApproval))
	mux.Handle("POST /api/addons/home-assistant/approvals/{id}/reject", s.admin(s.decideHAApproval))
	mux.Handle("GET /api/addons/webhooks", s.admin(s.listRegistryWebhooks))
	mux.Handle("POST /api/addons/webhooks", s.admin(s.createRegistryWebhook))
	mux.Handle("PUT /api/addons/webhooks/{id}", s.admin(s.updateRegistryWebhook))
	mux.Handle("DELETE /api/addons/webhooks/{id}", s.admin(s.deleteRegistryWebhook))
	mux.Handle("GET /api/addons/mcp/tokens", s.admin(s.listMCPTokens))
	mux.Handle("POST /api/addons/mcp/tokens", s.admin(s.createMCPToken))
	mux.Handle("DELETE /api/addons/mcp/tokens/{id}", s.admin(s.deleteMCPToken))
	mux.Handle("GET /api/addons/mcp/drafts", s.admin(s.listMCPDrafts))
	mux.Handle("POST /api/addons/mcp/drafts/{id}/approve", s.admin(s.approveMCPDraft))
	mux.Handle("POST /api/addons/mcp/drafts/{id}/reject", s.admin(s.rejectMCPDraft))
	mux.Handle("GET /api/settings/config", s.admin(s.getSettingsConfig))
	mux.Handle("PUT /api/settings/config", s.admin(s.putSettingsConfig))
	mux.Handle("POST /api/settings/metrics-token", s.admin(s.generateMetricsToken))
	mux.Handle("GET /api/settings/widget-token", s.admin(s.getWidgetToken))
	mux.Handle("POST /api/settings/widget-token", s.admin(s.generateWidgetToken))
	mux.Handle("DELETE /api/settings/widget-token", s.admin(s.revokeWidgetToken))
	mux.HandleFunc("GET /api/integrations/summary", s.handleIntegrationsSummary)
	mux.Handle("POST /api/settings/shared-vars", s.admin(s.saveSharedVar))
	mux.Handle("DELETE /api/settings/shared-vars/{id}", s.admin(s.deleteSharedVar))
	mux.Handle("GET /api/settings/connections", s.admin(s.getConnections))
	mux.Handle("PUT /api/settings/connections", s.admin(s.putConnections))
	mux.Handle("POST /api/settings/connections/oidc/test", s.admin(s.testOIDCConnection))
	mux.Handle("POST /api/settings/connections/coolify/test", s.admin(s.testCoolifyConnection))
	mux.Handle("POST /api/settings/connections/registry/test", s.admin(s.testRegistryConnection))
	mux.Handle("POST /api/settings/connections/grafana/test", s.admin(s.testGrafanaConnection))
	mux.Handle("GET /api/settings/backup/remote", s.admin(s.getRemoteBackup))
	mux.Handle("PUT /api/settings/backup/remote", s.admin(s.putRemoteBackup))
	mux.Handle("POST /api/settings/backup/remote/run", s.admin(s.runRemoteBackupNow))
	mux.Handle("POST /api/settings/backup/export", s.admin(s.exportBackup))
	mux.Handle("POST /api/settings/backup/import/preview", s.admin(s.importBackupPreview))
	mux.Handle("POST /api/settings/backup/import/apply", s.admin(s.importBackupApply))
	mux.Handle("POST /api/import/portainer/preview", s.admin(s.portainerPreview))
	mux.Handle("POST /api/import/portainer/apply", s.admin(s.portainerApply))
	mux.Handle("POST /api/import/monitors/preview", s.admin(s.monitorImportPreview))
	mux.Handle("POST /api/import/monitors/apply", s.admin(s.monitorImportApply))
	mux.Handle("GET /api/hosts/{host}/deleted-stacks", s.admin(s.listDeletedStacks))
	mux.Handle("POST /api/hosts/{host}/deleted-stacks/{name}/restore", s.admin(s.restoreDeletedStack))
	mux.Handle("GET /api/hosts/{host}/prune/preview", s.admin(s.prunePreview))
	mux.Handle("POST /api/hosts/{host}/prune", s.admin(s.pruneDisk))
	mux.Handle("GET /api/push/key", s.user(s.pushKey))
	mux.Handle("POST /api/push/subscriptions", s.user(s.pushSubscribe))
	mux.Handle("POST /api/push/subscriptions/delete", s.user(s.pushUnsubscribe))
	mux.Handle("POST /api/push/test", s.user(s.pushTest))
	mux.Handle("GET /api/auto-rollbacks", s.user(s.listAutoRollbacks))
	mux.Handle("POST /api/auto-rollbacks/{id}/ack", s.admin(s.ackAutoRollback))
	mux.Handle("POST /api/users", s.admin(s.createUser))
	mux.Handle("PUT /api/users/{id}/role", s.admin(s.revokes(s.setUserRole)))
	mux.Handle("POST /api/users/{id}/disable", s.admin(s.revokes(s.disableUser)))
	mux.Handle("POST /api/users/{id}/enable", s.admin(s.enableUser))
	mux.Handle("DELETE /api/users/{id}", s.admin(s.revokes(s.deleteUser)))
	mux.Handle("POST /api/users/{id}/reset", s.admin(s.resetUser))
	mux.Handle("DELETE /api/users/{id}/sessions", s.admin(s.revokes(s.revokeUserSessions)))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "Unknown API endpoint.")
	})
	mux.Handle("/", spa(web.Dist()))

	s.routes = mux.patterns
	adminHandler := s.secure(s.withAudit(s.accessLog(mux)))
	// /metrics sits outside the session and CSRF layers: Prometheus authenticates with
	// a bearer token. It comes after the custom-domain check, so a status page domain
	// never serves it (and the status listener has its own handler without it).
	metricsHandler := s.metrics.HandlerFunc(func() string { return s.effectiveMetricsToken(context.Background()) })
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = s.withClientIP(r)
		// Read-only demo (MOORAGE_DEMO): every change is refused here, before any handler,
		// for the API, the CLI socket, MCP and webhooks alike.
		if s.cfg.Demo && isMutating(r.Method) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": demoRefusal, "demo": true})
			return
		}
		if s.status.ServeCustomDomain(w, r) {
			return
		}
		if r.URL.Path == "/metrics" {
			metricsHandler.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == "/mcp" {
			s.handleMCP(w, r)
			return
		}
		if tok, action, ok := pushPath(r.URL.Path); ok {
			s.handlePushPing(w, r, tok, action)
			return
		}
		if tok, ok := strings.CutPrefix(r.URL.Path, "/api/webhooks/git/"); ok && tok != "" && !strings.Contains(tok, "/") { // M21G
			r.SetPathValue("token", tok)
			s.handleGitWebhook(w, r)
			return
		}
		if tok, ok := strings.CutPrefix(r.URL.Path, "/api/webhooks/registry/"); ok && tok != "" && !strings.Contains(tok, "/") {
			r.SetPathValue("token", tok)
			s.handleRegistryWebhook(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/status-assets/") {
			s.status.ServeAsset(w, r)
			return
		}
		if r.URL.Path == "/status" || strings.HasPrefix(r.URL.Path, "/status/") {
			s.status.ServeSlugRoute(w, r)
			return
		}
		// Forward-auth headers count only from a trusted proxy; from anyone else they are
		// removed here, before any handler could read them.
		if !s.proxy.Trusted(r) {
			s.proxy.Strip(r)
		}
		adminHandler.ServeHTTP(w, r)
	})
}

// secure adds security headers and the CSRF check.
func (s *Server) secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; "+
			"script-src 'self'; connect-src 'self'; font-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		isLocalCLI, _ := r.Context().Value(localCLIKey{}).(bool)
		hasBearer := strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Authorization"))), "bearer ")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !isLocalCLI && !hasBearer && r.Header.Get(csrfHeader) != "1" {
			writeErr(w, http.StatusForbidden, "Missing request header.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) user(h http.HandlerFunc) http.Handler  { return s.requireRole(h, false) }
func (s *Server) admin(h http.HandlerFunc) http.Handler { return s.requireRole(h, true) }

func (s *Server) requireRole(h http.HandlerFunc, admin bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Demo {
			// Everyone is the demo visitor: an admin who can look at everything and change
			// nothing (writes never get this far, see Handler).
			u := demoUser()
			ctx := context.WithValue(r.Context(), ctxKey{}, u)
			ctx = context.WithValue(ctx, authRefKey{}, authRef{kind: "local", username: u.Username})
			h(w, r.WithContext(ctx))
			return
		}
		if isLocalCLI, _ := r.Context().Value(localCLIKey{}).(bool); isLocalCLI {
			u := auth.User{ID: 0, Username: "cli:local", Role: "admin", Source: "local", DisplayName: "Local CLI"}
			if st := auditStateOf(r); st != nil {
				st.actor = u.Username
				st.req = r
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, u)
			ctx = context.WithValue(ctx, authRefKey{}, authRef{kind: "local", username: u.Username})
			h(w, r.WithContext(ctx))
			return
		}
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Authorization"))), "bearer ") {
			u, scopes, ok := s.authenticateBearer(r)
			if !ok {
				writeErr(w, http.StatusUnauthorized, "Invalid or expired API token.")
				return
			}
			if (admin && u.Role != "admin") || !tokenAllowsRequest(scopes, r, admin) {
				writeErr(w, http.StatusForbidden, "API token lacks permission for this action.")
				return
			}
			if r.URL.Path == assistantChatPath && !slices.Contains(scopes, "admin") {
				u.Role = "viewer" // a read or deploy token chats as a viewer: no Auto changes, no proposals to apply
			}
			if st := auditStateOf(r); st != nil {
				st.actor = u.Username
				st.req = r
			}
			ctx := context.WithValue(r.Context(), ctxKey{}, u)
			ctx = context.WithValue(ctx, authRefKey{}, authRef{kind: "bearer", secret: bearerSecret(r), userID: u.ID, username: u.Username})
			serveAsRole(h, w, r.WithContext(ctx), u.Role)
			return
		}
		tok, err := s.sessionToken(w, r)
		if err != nil {
			_, msg := externalRefusal(err)
			writeErr(w, http.StatusForbidden, msg)
			return
		}
		if tok == "" {
			writeErr(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		u, err := s.auth.SessionUser(r.Context(), tok)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "Your session expired. Sign in again.")
			return
		}
		if admin && u.Role != "admin" {
			writeErr(w, http.StatusForbidden, "Only admins can do this.")
			return
		}
		// The audit middleware sits outside the mux, so it learns the actor and the matched
		// request (pattern and path values) only from here.
		if st := auditStateOf(r); st != nil {
			st.actor = u.Username
			st.req = r
		}
		ctx := context.WithValue(context.WithValue(r.Context(), ctxKey{}, u), tokenKey{}, tok)
		ctx = context.WithValue(ctx, authRefKey{}, authRef{kind: "session", secret: tok, userID: u.ID, username: u.Username})
		serveAsRole(h, w, r.WithContext(ctx), u.Role)
	})
}

func currentUser(r *http.Request) auth.User {
	u, _ := r.Context().Value(ctxKey{}).(auth.User)
	return u
}

// ---- session & setup -------------------------------------------------------

type sessionResp struct {
	SetupRequired bool       `json:"setupRequired"`
	User          *auth.User `json:"user"`
	Version       string     `json:"version"`
	BootID        string     `json:"bootId"`
	Login         loginInfo  `json:"login"`
	// ProxyError is why a user named by the trusted proxy was refused.
	ProxyError string `json:"proxyError,omitempty"`
	// Demo is set in the read-only demo mode (MOORAGE_DEMO): the UI shows a banner.
	Demo bool `json:"demo,omitempty"`
}

// demoRefusal answers every change in the demo mode.
const demoRefusal = "This is a read-only demo, so changes are turned off. Install Moorage to try it for real."

// demoUser is the visitor of the demo mode.
func demoUser() auth.User {
	p := auth.PresetPreferences("advanced")
	return auth.User{ID: 0, Username: "demo", Role: "admin", Source: "local", DisplayName: "Demo visitor", Preferences: &p}
}

func newBootID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Server) session(w http.ResponseWriter, r *http.Request) {
	resp := sessionResp{SetupRequired: s.auth.SetupRequired(), Version: s.version, BootID: s.bootID, Login: s.loginInfo(r.Context())}
	if s.cfg.Demo {
		u := demoUser()
		resp.SetupRequired, resp.User, resp.Demo = false, &u, true
		writeJSON(w, http.StatusOK, resp)
		return
	}
	tok, err := s.sessionToken(w, r)
	if err != nil {
		_, resp.ProxyError = externalRefusal(err)
	} else if tok != "" {
		if u, err := s.auth.SessionUser(r.Context(), tok); err == nil {
			resp.User = &u
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) setupStart(w http.ResponseWriter, r *http.Request) {
	var req struct{ Token, Username, Password string }
	if !readJSON(w, r, &req) {
		return
	}
	secret, url, err := s.auth.SetupStart(r.Context(), clientIP(r), strings.TrimSpace(req.Token), strings.TrimSpace(req.Username), req.Password)
	if err != nil {
		s.authErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"secret": secret, "otpauthUrl": url})
}

func (s *Server) setupFinish(w http.ResponseWriter, r *http.Request) {
	var req struct{ Token, Username, Code string }
	if !readJSON(w, r, &req) {
		return
	}
	tok, u, err := s.auth.SetupFinish(r.Context(), clientOf(r), strings.TrimSpace(req.Token), strings.TrimSpace(req.Username), req.Code)
	if err != nil {
		s.authErr(w, err)
		return
	}
	s.audit(r.Context(), store.AuditEntry{Actor: u.Username, IP: clientIP(r), Action: auditSetup})
	s.setCookie(w, r, tok)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username, Password, Code string
		// Passkey replaces Code: the second factor from POST /api/login/passkey/options.
		Passkey *auth.PasskeyAssertion
	}
	if !readJSON(w, r, &req) {
		return
	}
	name := strings.TrimSpace(req.Username)
	var (
		tok    string
		u      auth.User
		err    error
		method string
	)
	if req.Passkey != nil {
		method = "passkey"
		tok, u, err = s.auth.LoginWithPasskey(r.Context(), clientOf(r), name, req.Password, *req.Passkey)
	} else {
		tok, u, err = s.auth.Login(r.Context(), clientOf(r), name, req.Password, req.Code)
	}
	if err != nil {
		// Only a real wrong-credentials answer is a failed sign-in. Rate-limited and
		// malformed attempts never reached the check (and the limiter bounds the rows).
		if errors.Is(err, auth.ErrInvalidCredentials) {
			s.audit(r.Context(), store.AuditEntry{Actor: triedName(name), IP: clientIP(r), Action: auditLoginFailed, Target: method, Outcome: store.AuditFailed})
		}
		s.authErr(w, err)
		return
	}
	s.audit(r.Context(), store.AuditEntry{Actor: u.Username, IP: clientIP(r), Action: auditLogin, Target: method})
	s.setCookie(w, r, tok)
	writeJSON(w, http.StatusOK, u)
}

// triedName shortens the username of a failed sign-in: it is free text from anyone.
func triedName(name string) string {
	if r := []rune(name); len(r) > 64 {
		return string(r[:64])
	}
	return name
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	redirect := ""
	if c, err := r.Cookie(cookieName); err == nil {
		// Only a live session is a sign-out; a stale cookie changes nothing.
		if u, err := s.auth.SessionUser(r.Context(), c.Value); err == nil {
			s.audit(r.Context(), store.AuditEntry{Actor: u.Username, IP: clientIP(r), Action: auditLogout})
			redirect = s.endSessionURL(u)
		}
		s.auth.Logout(r.Context(), c.Value) //nolint:errcheck // best effort
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: s.secureCookie(r)})
	if redirect != "" { // OIDC user: the UI may continue to the provider's logout
		writeJSON(w, http.StatusOK, map[string]string{"redirect": redirect})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, tok string) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		Secure: s.secureCookie(r), Expires: time.Now().Add(auth.SessionTTL),
	})
}

func (s *Server) secureCookie(r *http.Request) bool {
	if s.cfg.SecureCookiesSet {
		return s.cfg.SecureCookies
	}
	if r.TLS != nil {
		return true
	}
	if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		return true
	}
	return strings.HasPrefix(s.effectivePublicURL(r.Context()), "https://")
}

func (s *Server) authErr(w http.ResponseWriter, err error) {
	var ve auth.ValidationError
	var re auth.RefusedError
	switch {
	case errors.As(err, &ve):
		writeErr(w, http.StatusBadRequest, ve.Msg)
	case errors.As(err, &re):
		writeErr(w, http.StatusConflict, re.Msg)
	case errors.Is(err, auth.ErrBadLink):
		writeErr(w, http.StatusBadRequest, sentence(err))
	case errors.Is(err, auth.ErrUserNotFound):
		writeErr(w, http.StatusNotFound, "User not found.")
	case errors.Is(err, auth.ErrSessionNotFound):
		writeErr(w, http.StatusNotFound, "Session not found.")
	case errors.Is(err, auth.ErrPasskeyNotFound):
		writeErr(w, http.StatusNotFound, "Passkey not found.")
	case errors.Is(err, auth.ErrNoSession):
		writeErr(w, http.StatusUnauthorized, "Your session expired. Sign in again.")
	case errors.Is(err, auth.ErrRateLimited):
		writeErr(w, http.StatusTooManyRequests, err.Error())
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrBadSetupToken):
		writeErr(w, http.StatusUnauthorized, sentence(err))
	case errors.Is(err, auth.ErrSetupClosed):
		writeErr(w, http.StatusConflict, sentence(err))
	default:
		if !reportErr(w, err) {
			s.log.Error("auth", "err", err)
		}
		writeErr(w, http.StatusInternalServerError, "Something went wrong. Check the Moorage log.")
	}
}

// ---- hosts -----------------------------------------------------------------

// hostOf resolves {host} from the path. write=true also refuses read-only agents.
func (s *Server) hostOf(w http.ResponseWriter, r *http.Request, write bool) (host.Host, bool) {
	h, code, msg := s.resolveHost(r, write)
	if h == nil {
		writeErr(w, code, msg)
		return nil, false
	}
	return h, true
}

// resolveHost is hostOf without writing the response, for the terminal WebSocket,
// which reports refusals as frames after the upgrade.
func (s *Server) resolveHost(r *http.Request, write bool) (host.Host, int, string) {
	return s.resolveHostID(r.Context(), r.PathValue("host"), write)
}

// resolveHostID is resolveHost for a host id that isn't in the path (imports).
func (s *Server) resolveHostID(ctx context.Context, id string, write bool) (host.Host, int, string) {
	if s.reg == nil {
		return nil, http.StatusNotFound, "Host not found."
	}
	h, e, err := s.reg.Get(ctx, id)
	switch {
	case errors.Is(err, host.ErrUnknownHost):
		return nil, http.StatusNotFound, "Host not found."
	case errors.Is(err, host.ErrOffline):
		msg := e.Name + " hasn't connected yet. Start its agent with the join token."
		if !e.LastSeen.IsZero() {
			msg = e.Name + " is offline, last seen " + e.LastSeen.Format("2 Jan 15:04") + "."
		}
		return nil, http.StatusServiceUnavailable, msg
	case err != nil:
		code, msg := s.errStatus(err)
		return nil, code, msg
	}
	if write && e.ReadOnly {
		return nil, http.StatusForbidden, sentence(host.ErrHostReadOnly)
	}
	return h, 0, ""
}

func (s *Server) listHosts(w http.ResponseWriter, r *http.Request) {
	if s.reg == nil {
		writeJSON(w, http.StatusOK, map[string]any{"hosts": []host.Entry{}})
		return
	}
	ctx := r.Context()
	list, err := s.reg.List(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if list == nil {
		list = []host.Entry{}
	}
	for i := range list {
		envIP := list[i].HostIP
		list[i].HostIP, list[i].BaseDomain, list[i].HostIPFromEnv, list[i].BaseDomainFromEnv =
			s.effectiveHostNetwork(ctx, list[i].ID, list[i].HostIP, list[i].BaseDomain)
		e := list[i]
		e.HostIP = envIP
		var def string
		list[i].Addresses, def = s.hostAddresses(ctx, list[i].ID, e)
		if def != "" {
			list[i].HostIP = def
		}
		list[i].DefaultStacksDir = s.resolveDefaultStacksDir(ctx, list[i].ID, list[i])
	}
	agentPublicAddr := s.effectiveAgentPublicAddr(ctx)
	metrics := s.metricsInfo(ctx)
	if viewerReq(r) {
		for i := range list {
			maskHostEntryForViewer(&list[i])
		}
		agentPublicAddr = maskAddressField(agentPublicAddr)
		if u, ok := metrics["url"].(string); ok {
			if v := viewerURL(u); v != "" {
				metrics["url"] = v
			} else {
				delete(metrics, "url")
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"hosts": list, "agentPort": s.agentPort(), "agentPublicAddr": agentPublicAddr,
		"acceptsAgents": s.hub != nil, "metrics": metrics,
	})
}

// metricsInfo tells the UI whether /metrics is on and where, never the token. Without
// MOORAGE_PUBLIC_URL the UI builds the URL from the address it was opened at.
func (s *Server) metricsInfo(ctx context.Context) map[string]any {
	info := map[string]any{"enabled": s.effectiveMetricsToken(ctx) != ""}
	if pub := s.effectivePublicURL(ctx); pub != "" {
		info["url"] = pub + "/metrics"
	}
	return info
}

func (s *Server) agentPort() string {
	_, port, err := net.SplitHostPort(s.cfg.AgentListen)
	if err != nil {
		return ""
	}
	return port
}

func (s *Server) hostInfo(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	info := h.Info(r.Context())
	info.HostIP, info.BaseDomain, _, _ = s.effectiveHostNetwork(r.Context(), r.PathValue("host"), info.HostIP, info.BaseDomain)
	if viewerReq(r) {
		maskHostInfoForViewer(&info)
	}
	writeJSON(w, http.StatusOK, info)
}

func hostName(w http.ResponseWriter, r *http.Request) (string, bool) {
	var req struct{ Name string }
	if !readJSON(w, r, &req) {
		return "", false
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > 40 {
		writeErr(w, http.StatusBadRequest, "Give the host a name of 1–40 characters.")
		return "", false
	}
	return name, true
}

// addAgent creates a one-time join token for a new host.
func (s *Server) addAgent(w http.ResponseWriter, r *http.Request) {
	if s.hub == nil {
		writeErr(w, http.StatusConflict, "The agent port is off. Set MOORAGE_AGENT_LISTEN and restart Moorage.")
		return
	}
	name, ok := hostName(w, r)
	if !ok {
		return
	}
	tok, exp, err := s.hub.NewJoinToken(r.Context(), name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("agent join token created", "name", name, "user", currentUser(r).Username)
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "expires": exp, "agentPort": s.agentPort()})
}

// listJoinTokens lists the join tokens still open: unused, or used by an agent that
// hasn't connected yet (its retry window, see store.JoinRetryWindow).
func (s *Server) listJoinTokens(w http.ResponseWriter, r *http.Request) {
	toks, err := s.store.JoinTokens(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tokens": toks, "agentPort": s.agentPort(), "agentPortOff": s.hub == nil})
}

// cancelJoinToken deletes an open join token (and a never-connected agent it created).
func (s *Server) cancelJoinToken(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusNotFound, "Join token not found.")
		return
	}
	name, err := s.store.DeleteJoinToken(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "Join token not found.")
		return
	}
	if err != nil {
		s.engErr(w, err)
		return
	}
	setAuditTarget(r, name)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) renameHost(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name             *string `json:"name"`
		HostIP           *string `json:"hostIp"`
		BaseDomain       *string `json:"baseDomain"`
		DefaultStacksDir *string `json:"defaultStacksDir"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx := r.Context()
	hostID := r.PathValue("host")
	if s.reg == nil {
		writeErr(w, http.StatusNotFound, "Host not found.")
		return
	}
	_, entry, err := s.reg.Get(ctx, hostID)
	if errors.Is(err, host.ErrUnknownHost) {
		writeErr(w, http.StatusNotFound, "Host not found.")
		return
	}

	if req.Name != nil && hostID != host.LocalID {
		name := strings.TrimSpace(*req.Name)
		if name == "" || len([]rune(name)) > 40 {
			writeErr(w, http.StatusBadRequest, "Give the host a name of 1–40 characters.")
			return
		}
		if err := s.store.RenameAgent(ctx, hostID, name); err != nil {
			writeErr(w, http.StatusNotFound, "Host not found.")
			return
		}
		if s.hub != nil {
			go s.hub.PushWatchdog(context.Background())
		}
	}
	if req.HostIP != nil && strings.TrimSpace(entry.HostIP) == "" {
		v := strings.TrimSpace(*req.HostIP)
		if strings.ContainsAny(v, " /\\?#") {
			writeErr(w, http.StatusBadRequest, "Primary IP or hostname must not contain spaces or slashes.")
			return
		}
		if err := s.setPrimaryAddress(ctx, hostID, v); err != nil {
			s.engErr(w, err)
			return
		}
	}
	if req.BaseDomain != nil && strings.TrimSpace(entry.BaseDomain) == "" {
		v := strings.Trim(strings.ToLower(strings.TrimSpace(*req.BaseDomain)), "./")
		if strings.ContainsAny(v, " /\\?#:") {
			writeErr(w, http.StatusBadRequest, "Base domain must be a bare domain name (for example apps.example.com).")
			return
		}
		if err := s.store.SetSetting(ctx, store.BaseDomainKey(hostID), v); err != nil {
			s.engErr(w, err)
			return
		}
	}
	if req.DefaultStacksDir != nil {
		v := strings.TrimSpace(*req.DefaultStacksDir)
		if !validHostStacksDir(entry, v) {
			writeErr(w, http.StatusBadRequest, "Default stacks folder must be one of this host's configured stacks folders.")
			return
		}
		if err := s.store.SetSetting(ctx, store.DefaultStacksDirKey(hostID), v); err != nil {
			s.engErr(w, err)
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// removeHost unpairs an agent: its certificate is no longer accepted.
func (s *Server) removeHost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("host")
	if id == host.LocalID {
		writeErr(w, http.StatusBadRequest, "The local host can't be removed.")
		return
	}
	if _, err := s.store.AgentByID(r.Context(), id); err != nil {
		writeErr(w, http.StatusNotFound, "Host not found.")
		return
	}
	if err := s.store.DeleteAgent(r.Context(), id); err != nil {
		s.engErr(w, err)
		return
	}
	s.reg.Disconnect(id)
	s.deps.HostRemoved(id)
	s.haRemoveHost(id)
	if s.hub != nil {
		go s.hub.PushWatchdog(context.Background())
	}
	s.log.Info("agent removed", "agent", id, "user", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}

// ---- stacks ----------------------------------------------------------------

func (s *Server) hostEffectiveIP(ctx context.Context, hostID string) string {
	if s.reg == nil {
		return ""
	}
	ip, _ := s.hostLinkAddresses(ctx, hostID)
	return ip
}

// hostLinkAddresses returns the default address of a host and its other addresses for
// service links (M17B).
func (s *Server) hostLinkAddresses(ctx context.Context, hostID string) (string, []engine.HostAddress) {
	if s.reg == nil {
		return "", nil
	}
	_, entry, err := s.reg.Get(ctx, hostID)
	if errors.Is(err, host.ErrUnknownHost) {
		return "", nil
	}
	list, def := s.hostAddresses(ctx, hostID, entry)
	return def, alternativeAddresses(list)
}

func (s *Server) listStacks(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	ctx := r.Context()
	hostID := r.PathValue("host")
	list, err := h.ListStacks(ctx)
	proxyOn, _ := s.store.AddonEnabled(ctx, addonProxyLabels)
	coolifyOn, _ := s.store.AddonEnabled(ctx, addonCoolify)
	hostIP, altAddrs := s.hostLinkAddresses(ctx, hostID)
	manual := s.manualLinks(ctx, hostID)
	tsByLocal, _ := tsLocalPortMap(s.hostTailscaleStatus(ctx, hostID, h))
	var portByProject map[string][]string
	var hostNetPortsByProj map[string][]int
	var ctrs []engine.ContainerInfo
	var native map[int]bool
	if cm, isCM := h.(host.ContainerManager); isCM {
		if fetched, cerr := cm.Containers(ctx); cerr == nil {
			ctrs = fetched
			portByProject = map[string][]string{}
			hostNetPortsByProj = map[string][]int{}
			for _, c := range ctrs {
				if c.Project == "" || c.State != "running" || len(c.URLs) > 0 {
					continue
				}
				portByProject[c.Project] = append(portByProject[c.Project], c.Ports...)
				if c.HostNetwork && len(c.ExposedPorts) > 0 {
					hostNetPortsByProj[c.Project] = mergeIntPorts(hostNetPortsByProj[c.Project], c.ExposedPorts)
				}
			}
			if len(hostNetPortsByProj) > 0 && hostIP != "" {
				native = s.nativeListening(ctx, hostID, h)
			}
		}
	}

	var lblMeta map[string]coolifyRes
	var deploying map[string]bool
	var helperProjects map[string]bool
	if coolifyOn {
		lblMeta, deploying = labelCoolifyMeta(ctrs)
		s.recordCoolifyLabels(hostID, lblMeta)
		helperProjects = map[string]bool{}
		for _, c := range ctrs {
			if c.Project != "" && isCoolifyHelperContainer(c) {
				helperProjects[c.Project] = true
			}
		}
	}

	filtered := list[:0]
	seenProj := map[string]bool{}
	for i := range list {
		if coolifyOn && (helperProjects[list[i].Name] || strings.HasPrefix(list[i].Location, "/artifacts/")) {
			continue
		}
		seenProj[list[i].Name] = true
		proj := list[i].Name
		hasExplicit := len(list[i].URLs) > 0
		if proxyOn && len(list[i].ProxyURLs) > 0 {
			list[i].URLs = mergeURLs(list[i].URLs, list[i].ProxyURLs, 10)
		}
		if !hasExplicit {
			for k, urls := range manual {
				if strings.HasPrefix(k, proj+"/") {
					list[i].URLs = mergeURLs(urls, list[i].URLs, 10)
				}
			}
			if hostIP != "" && len(portByProject[proj]) > 0 {
				list[i].URLs = mergeURLs(list[i].URLs, hostPortURLs(hostIP, portByProject[proj]), 10)
				list[i].AltURLs = hostAltURLs(altAddrs, portByProject[proj])
			}
			if len(tsByLocal) > 0 {
				for _, raw := range portByProject[proj] {
					if b, ok := engine.ParsePortString(raw); ok && engine.IsLoopbackIP(b.IP) {
						for _, e := range tsByLocal[b.Public] {
							list[i].URLs = mergeURLs(list[i].URLs, []string{e.URL}, 10)
						}
					}
				}
				for _, p := range hostNetPortsByProj[proj] {
					for _, e := range tsByLocal[p] {
						list[i].URLs = mergeURLs(list[i].URLs, []string{e.URL}, 10)
					}
				}
			}
			if len(list[i].URLs) == 0 && hostIP != "" && len(hostNetPortsByProj[proj]) > 0 {
				for _, p := range hostNetPortsByProj[proj] {
					if native[p] {
						list[i].URLs = mergeURLs(list[i].URLs, []string{portLink(hostIP, p)}, 10)
					}
				}
			}
		}
		list[i].ProxyURLs = nil
		if coolifyOn {
			s.enrichCoolifySummary(ctx, hostID, &list[i], lblMeta, deploying)
		}
		filtered = append(filtered, list[i])
	}
	// Include stopped/undeployed Coolify API resources that have no running containers yet.
	if coolifyOn && s.coolify != nil {
		for _, cr := range s.coolify.listHost(hostID) {
			if seenProj[cr.UUID] {
				continue
			}
			sm := engine.StackSummary{
				Name:           cr.UUID,
				Managed:        false,
				Status:         engine.StatusStopped,
				DisplayName:    cr.Name,
				CoolifyUUID:    cr.UUID,
				CoolifyType:    cr.Type,
				CoolifyProject: cr.Project,
				CoolifyEnv:     cr.Environment,
				CoolifyURL:     cr.URL,
				CoolifyPR:      cr.PullRequest,
			}
			if cr.FQDN != "" {
				for _, u := range strings.Split(cr.FQDN, ",") {
					u = strings.TrimSpace(u)
					if strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "https://") {
						sm.URLs = append(sm.URLs, u)
					}
				}
			}
			filtered = append(filtered, sm)
		}
	}
	list = filtered
	if viewerReq(r) {
		for i := range list {
			maskSummaryForViewer(&list[i])
		}
	}
	resp := map[string]any{"stacks": list}
	if list == nil {
		resp["stacks"] = []engine.StackSummary{}
	}
	if err != nil {
		resp["error"] = "Docker isn't reachable, showing stacks from the folder only."
		s.log.Warn("list stacks", "host", hostID, "err", err)
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) getStack(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	ctx := r.Context()
	hostID := r.PathValue("host")
	st, err := h.GetStack(ctx, r.PathValue("name"))
	if err != nil {
		if errors.Is(err, engine.ErrNotFound) {
			if coolifyOn, _ := s.store.AddonEnabled(ctx, addonCoolify); coolifyOn {
				if cr := s.coolifyResFor(ctx, hostID, r.PathValue("name")); cr != nil {
					st = engine.Stack{
						StackSummary: engine.StackSummary{
							Name:           cr.UUID,
							Managed:        false,
							Status:         engine.StatusStopped,
							DisplayName:    cr.Name,
							CoolifyUUID:    cr.UUID,
							CoolifyType:    cr.Type,
							CoolifyProject: cr.Project,
							CoolifyEnv:     cr.Environment,
							CoolifyURL:     cr.URL,
							CoolifyPR:      cr.PullRequest,
						},
					}
					err = nil
				}
			}
		}
		if err != nil {
			s.engErr(w, err)
			return
		}
	}
	if coolifyOn, _ := s.store.AddonEnabled(ctx, addonCoolify); coolifyOn {
		var lblMeta map[string]coolifyRes
		var deploying map[string]bool
		if cm, isCM := h.(host.ContainerManager); isCM {
			if ctrs, cerr := cm.Containers(ctx); cerr == nil {
				lblMeta, deploying = labelCoolifyMeta(ctrs)
				s.recordCoolifyLabels(hostID, lblMeta)
			}
		}
		s.enrichCoolifySummary(ctx, hostID, &st.StackSummary, lblMeta, deploying)
	}
	links := s.decorateStackLinks(ctx, hostID, h, &st)
	if viewerReq(r) {
		maskStackForViewer(&st)
		maskServiceLinksForViewer(links)
	}
	writeJSON(w, http.StatusOK, struct {
		engine.Stack
		ServiceLinks []serviceLink `json:"serviceLinks"`
	}{st, links})
}

func mergeURLs(base, extra []string, max int) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(base)+len(extra))
	for _, u := range base {
		if !seen[u] && len(out) < max {
			seen[u] = true
			out = append(out, u)
		}
	}
	for _, u := range extra {
		if !seen[u] && len(out) < max {
			seen[u] = true
			out = append(out, u)
		}
	}
	return out
}

func (s *Server) stackStats(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	stats, err := h.Stats(r.Context(), r.PathValue("name"))
	if err != nil {
		s.engErr(w, err)
		return
	}
	if stats == nil {
		stats = []engine.Stat{}
	}
	writeJSON(w, http.StatusOK, stats)
}

type stackFiles struct {
	Name    string `json:"name"`
	Compose string `json:"compose"`
	Env     string `json:"env"`
}

func (s *Server) createStack(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req struct {
		stackFiles
		Dir string `json:"dir"`
		// Template is set when the files were rendered from a template. It only changes
		// the first version message; the files are the admin's reviewed ones.
		Template *templateRef `json:"template"`
		// Trial (M21J): create the stack with limits and an end time, and start it.
		Trial *trialRequest `json:"trial"`
		// ExtraFiles (M23#13): auxiliary text files (e.g. Dockerfile) written into the stack folder.
		ExtraFiles map[string]string `json:"extraFiles"`
		// Git (M23#13): immediately link the created stack to this Git source.
		Git *gitLinkReq `json:"git"`
		// AttachStack (M23#15): when creating a sidecar template, add manual dependency to this stack.
		AttachStack string `json:"attachStack"`
		// Archive (M24): id of an uploaded ZIP (uploadStackZip); its other files are unpacked after Save.
		Archive string `json:"archive"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	var extraFiler host.StackFiler
	if len(req.ExtraFiles) > 0 {
		sf, isFiler := h.(host.StackFiler)
		if !isFiler {
			writeErr(w, http.StatusNotImplemented, "This host does not support saving extra files with a new stack.")
			return
		}
		for rel, content := range req.ExtraFiles {
			clean := strings.TrimSpace(strings.ReplaceAll(rel, "\\", "/"))
			if clean == "" || strings.HasPrefix(clean, "/") || strings.Contains(clean, "..") || clean == "compose.yaml" || clean == "compose.yml" || clean == ".env" || strings.Contains(clean, "/") {
				writeErr(w, http.StatusBadRequest, "Invalid extra file name: "+rel)
				return
			}
			if len(content) > engine.MaxStackFile {
				writeErr(w, http.StatusBadRequest, "Extra file too large: "+rel)
				return
			}
		}
		extraFiler = sf
	}
	var archive []byte
	var archiver host.StackArchiver
	if req.Archive != "" {
		var found, isArch bool
		archive, found = takeZipUpload(req.Archive, currentUser(r).Username, r.PathValue("host"))
		archiver, isArch = h.(host.StackArchiver)
		if !isArch {
			writeErr(w, http.StatusNotImplemented, "This host can't unpack an archive into a stack.")
			return
		}
		if !found {
			writeErr(w, http.StatusBadRequest, "The uploaded archive expired; upload it again.")
			return
		}
	}
	if req.Git != nil {
		gl := *req.Git
		normalizeGitLinkReq(&gl)
		if (gl.Auth == "token" || gl.Auth == "ssh") && gl.Secret == "" {
			writeErr(w, http.StatusBadRequest, "Give the access token or the deploy key.")
			return
		}
		if err := gitsync.CheckSource(gitsync.Source{URL: gl.URL, Branch: gl.Branch, Path: gl.Path, Auth: gl.Auth, Secret: gl.Secret}); err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	if req.Trial != nil {
		limited, err := req.Trial.apply(req.Compose)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		req.Compose = limited
	}
	note, ok := s.templateNote(r, req.Template)
	if !ok {
		writeErr(w, http.StatusBadRequest, "Unknown template.")
		return
	}
	name, user := strings.TrimSpace(req.Name), currentUser(r).Username
	req.Env = s.expandSharedSecrets(r.Context(), r.PathValue("host"), req.Env)
	gres, err := s.materializeStack(r.Context(), r.PathValue("host"), h, name, req.Compose, req.Env)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Can't generate values: "+err.Error())
		return
	}
	req.Compose, req.Env = gres.Compose, gres.Env
	targetDir := s.resolveCreateDir(r.Context(), r.PathValue("host"), req.Dir)
	if dc, isDir := h.(host.DirCreator); isDir && targetDir != "" {
		err = dc.CreateInDir(r.Context(), name, targetDir, req.Compose, req.Env, user, note)
	} else if nc, isNoted := h.(host.NotedCreator); isNoted && note != "" {
		err = nc.CreateNoted(r.Context(), name, req.Compose, req.Env, user, note)
	} else {
		err = h.Save(r.Context(), name, req.Compose, req.Env, user, true)
	}
	if err != nil {
		s.engErr(w, err)
		return
	}
	for rel, content := range req.ExtraFiles {
		if err := extraFiler.WriteStackFile(r.Context(), name, strings.TrimSpace(rel), content, user); err != nil {
			_ = h.Delete(r.Context(), name, user)
			s.engErr(w, err)
			return
		}
	}
	if archive != nil {
		if err := archiver.WriteStackArchive(r.Context(), name, archive); err != nil {
			_ = h.Delete(r.Context(), name, user)
			s.engErr(w, err)
			return
		}
		dropZipUpload(req.Archive)
	}
	s.log.Info("stack created", "host", r.PathValue("host"), "stack", name, "user", user, "template", req.Template != nil)
	detail := ""
	if req.Template != nil {
		detail = "from template " + req.Template.ID
		_ = s.store.SetStackTemplate(r.Context(), r.PathValue("host"), name, req.Template.Source, req.Template.ID)
	}
	s.stackEvent(r, name, "create", detail)
	setAuditStack(r, name)
	s.KickHomeAssistant()
	if attach := strings.TrimSpace(req.AttachStack); attach != "" && templates.IDPattern.MatchString(attach) && attach != name {
		if _, err := s.store.AddManualDep(r.Context(), store.StackRef{HostID: r.PathValue("host"), Stack: name}, store.StackRef{HostID: r.PathValue("host"), Stack: attach}, user); err == nil && s.deps != nil {
			s.deps.Reload(r.Context())
		}
	}
	out := map[string]any{"name": name, "generated": gres.Generated, "generatedNote": generatedSummary(gres.Generated)}
	if req.Git != nil {
		gitDTO, code, gitErr := s.applyGitLink(r.Context(), r, r.PathValue("host"), name, *req.Git)
		if gitErr != "" {
			if code < 500 {
				out["gitError"] = gitErr
			} else {
				out["gitError"] = "Could not link stack to Git."
			}
		} else if gitDTO.WebhookURL != "" {
			out["webhookUrl"] = gitDTO.WebhookURL
		}
	}
	if req.Trial != nil {
		op, err := s.startTrial(r, h, name, *req.Trial)
		if err != nil {
			out["trialError"] = err.Error()
		} else {
			out["op"] = op
		}
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) updateStack(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req stackFiles
	if !readJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	// M21G: compose from Git is read-only here; .env stays editable
	if g, linked := s.gitLinked(r.Context(), r.PathValue("host"), name); linked {
		if cur, err := h.GetStack(r.Context(), name); err == nil && cur.Compose != req.Compose {
			writeErr(w, http.StatusConflict, errGitReadOnly(g).Error())
			return
		}
	}
	req.Env = s.expandSharedSecrets(r.Context(), r.PathValue("host"), req.Env)
	gres := lint.GenResult{Compose: req.Compose, Env: req.Env}
	if st, err := h.GetStack(r.Context(), name); err != nil || !st.Self {
		// Moorage's own stack is applied through Apply & restart and never generates.
		if gres, err = s.materializeStack(r.Context(), r.PathValue("host"), h, name, req.Compose, req.Env); err != nil {
			writeErr(w, http.StatusBadRequest, "Can't generate values: "+err.Error())
			return
		}
	}
	if err := h.Save(r.Context(), name, gres.Compose, gres.Env, currentUser(r).Username, false); err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("stack saved", "host", r.PathValue("host"), "stack", name, "user", currentUser(r).Username)
	s.stackEvent(r, name, "edit", "")
	if !gres.Changed && len(gres.Generated) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"generated": gres.Generated, "generatedNote": generatedSummary(gres.Generated), "compose": gres.Compose, "env": gres.Env})
}

// selfApply saves the stack Moorage runs from and hands `compose up` to a helper
// container, which restarts Moorage and rolls back if it doesn't come back.
func (s *Server) selfApply(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	sa, ok := h.(host.SelfApplier)
	if !ok {
		writeErr(w, http.StatusNotImplemented, "This host can't apply changes to Moorage's own stack.")
		return
	}
	var req stackFiles
	if !readJSON(w, r, &req) {
		return
	}
	name := r.PathValue("name")
	if why := s.selfApplyBlocked(r, r.PathValue("host"), h, name, req.Compose, req.Env); why != "" {
		writeErr(w, http.StatusUnprocessableEntity, why)
		return
	}
	if err := sa.SelfApply(r.Context(), name, req.Compose, req.Env, currentUser(r).Username); err != nil {
		if host.IsUnsupported(err) {
			writeErr(w, http.StatusNotImplemented, "Update the agent to apply changes to the stack it runs from.")
			return
		}
		s.engErr(w, err)
		return
	}
	s.log.Info("self stack apply started", "host", r.PathValue("host"), "stack", name, "user", currentUser(r).Username)
	s.stackEvent(r, name, "up", "Apply & restart")
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) deleteStack(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	name := r.PathValue("name")
	if err := h.Delete(r.Context(), name, currentUser(r).Username); err != nil {
		s.engErr(w, err)
		return
	}
	_ = s.store.DeleteStackMetrics(r.Context(), r.PathValue("host"), name) // M21I
	_ = s.store.DeleteGitStack(r.Context(), r.PathValue("host"), name)     // M21G
	_ = s.store.DeleteTrial(r.Context(), r.PathValue("host"), name)        // M21J
	_ = s.store.DeleteStackSetupMeta(r.Context(), r.PathValue("host"), name)
	s.haRemoveStack(r.PathValue("host"), name)
	s.log.Info("stack deleted", "host", r.PathValue("host"), "stack", name, "user", currentUser(r).Username)
	s.stackEvent(r, name, "delete", "")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runAction(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	name, action, user := r.PathValue("name"), r.PathValue("action"), currentUser(r).Username
	action = s.deployAction(r.Context(), r.PathValue("host"), name, action, r.URL.Query().Get("strategy"))
	if actionEvent[action] == "deploy" || actionEvent[action] == "update" {
		// keywords left by an edit outside Moorage are materialized (own version) first
		if err := s.materializeSaved(r.Context(), r.PathValue("host"), h, name, user); err != nil {
			writeErr(w, http.StatusUnprocessableEntity, "Can't deploy: "+err.Error())
			return
		}
		if b := s.deployBlocked(r.Context(), r.PathValue("host"), h, name); b != nil {
			writeErr(w, http.StatusUnprocessableEntity, "Can't deploy: "+b.Message)
			return
		}
	}
	var op engine.OpInfo
	var err error
	verified := false
	if action == "pull" {
		op, verified, err = s.verifiedSelfPull(r.Context(), h, name)
	}
	if !verified {
		op, err = h.RunAction(r.Context(), name, action, user)
	}
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("stack action", "host", r.PathValue("host"), "stack", name, "action", action, "user", user)
	if kind := actionEvent[action]; kind != "" {
		s.stackEvent(r, name, kind, "")
	}
	s.watchOp(h, r.PathValue("host"), name, action, op.ID)
	if action == "rolling" || action == "rolling-update" {
		s.watchRollback(h, r.PathValue("host"), name, op.ID)
	}
	writeJSON(w, http.StatusAccepted, op)
	s.KickHomeAssistant()
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	list, err := h.History(r.Context(), r.PathValue("name"))
	if err != nil {
		s.engErr(w, err)
		return
	}
	if list == nil {
		list = []engine.Version{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) stackVersion(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, false)
	if !ok {
		return
	}
	v, err := h.Version(r.Context(), r.PathValue("name"), r.PathValue("hash"))
	if err != nil {
		s.engErr(w, err)
		return
	}
	if viewerReq(r) {
		maskVersionDetailForViewer(&v)
	}
	writeJSON(w, http.StatusOK, v)
}

// restore writes an older version back and optionally deploys it right away.
func (s *Server) restore(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Hash   string `json:"hash"`
		Deploy bool   `json:"deploy"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	name, user := r.PathValue("name"), currentUser(r).Username
	v, err := h.Restore(r.Context(), name, req.Hash, user)
	if err != nil {
		s.engErr(w, err)
		return
	}
	s.log.Info("stack restored", "host", r.PathValue("host"), "stack", name, "version", req.Hash, "user", user)
	short := req.Hash
	if len(short) > 7 {
		short = short[:7]
	}
	if req.Deploy {
		s.stackEvent(r, name, "rollback", "to "+short)
	} else {
		s.stackEvent(r, name, "edit", "restored "+short)
	}
	resp := map[string]any{"version": v}
	if req.Deploy {
		op, err := h.RunAction(r.Context(), name, "up", user)
		if err != nil {
			resp["deployError"] = sentence(err)
		} else {
			resp["op"] = op
			s.log.Info("stack action", "host", r.PathValue("host"), "stack", name, "action", "up", "user", user)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) convert(w http.ResponseWriter, r *http.Request) {
	var req struct{ Command string }
	if !readJSON(w, r, &req) {
		return
	}
	res, err := convert.DockerRun(req.Command)
	if err != nil {
		writeErr(w, http.StatusBadRequest, sentence(err))
		return
	}
	if viewerReq(r) {
		res.YAML = maskComposeForViewer(res.YAML, "")
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) engErr(w http.ResponseWriter, err error) {
	code, msg := s.errStatusQuiet(err)
	if code >= 500 && !reportErr(w, err) {
		s.log.Error("engine", "err", err)
	}
	writeErr(w, code, msg)
}

// errStatus maps an engine or host error to an HTTP status and a user-facing message.
func (s *Server) errStatus(err error) (int, string) {
	code, msg := s.errStatusQuiet(err)
	if code >= 500 {
		s.log.Error("engine", "err", err)
	}
	return code, msg
}

// errStatusQuiet maps an engine error to a status without logging it.
func (s *Server) errStatusQuiet(err error) (int, string) {
	var ve engine.ValidationError
	switch {
	case errors.As(err, &ve):
		return http.StatusUnprocessableEntity, ve.Msg
	case errors.Is(err, engine.ErrNotFound), errors.Is(err, engine.ErrNoHistory), errors.Is(err, host.ErrOpNotFound),
		errors.Is(err, engine.ErrContainerNotInStack):
		return http.StatusNotFound, sentence(err)
	case errors.Is(err, engine.ErrInvalidName):
		return http.StatusBadRequest, "Stack name: " + err.Error() + "."
	case errors.Is(err, engine.ErrBusy), errors.Is(err, engine.ErrExists), errors.Is(err, engine.ErrHasRunning):
		return http.StatusConflict, sentence(err)
	case errors.Is(err, engine.ErrSelfUpdateLocked):
		return http.StatusConflict, err.Error()
	case errors.Is(err, engine.ErrSelfStack):
		return http.StatusConflict, sentence(err)
	case errors.Is(err, engine.ErrHistoryOff), errors.Is(err, host.ErrOffline):
		return http.StatusServiceUnavailable, sentence(err)
	case errors.Is(err, engine.ErrReadOnly), errors.Is(err, host.ErrHostReadOnly), errors.Is(err, host.ErrTerminalDisabled),
		errors.Is(err, engine.ErrExternalLocked), errors.Is(err, engine.ErrHostTerminalLocked), errors.Is(err, engine.ErrExecLocked):
		return http.StatusForbidden, sentence(err)
	case errors.Is(err, engine.ErrInvalidShell):
		return http.StatusBadRequest, sentence(err)
	case errors.Is(err, engine.ErrContainerNotRunning):
		return http.StatusConflict, sentence(err)
	case errors.Is(err, engine.ErrManualEdit):
		return http.StatusUnprocessableEntity, err.Error()
	default:
		return http.StatusBadGateway, "Docker returned an error: " + err.Error()
	}
}

// ---- helpers ---------------------------------------------------------------

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 2*engine.MaxFileSize+4096)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		writeErr(w, http.StatusBadRequest, "The request couldn't be read.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v) //nolint:errcheck // client went away
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// sentence capitalises an error message and ends it with a period.
func sentence(err error) string {
	m := err.Error()
	if m == "" {
		return m
	}
	m = strings.ToUpper(m[:1]) + m[1:]
	if !strings.HasSuffix(m, ".") {
		m += "."
	}
	return m
}

// clientIP uses the TCP peer address; forwarded headers are not trusted.
func clientIP(r *http.Request) string {
	if ip, ok := r.Context().Value(clientIPKey{}).(string); ok {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

type clientIPKey struct{}

// withClientIP records the visitor's address for audit and rate limits (M20L): the last
// X-Forwarded-For entry when the TCP peer is a trusted proxy (MOORAGE_TRUSTED_PROXIES, or
// loopback with MOORAGE_TAILSCALE_SERVE), otherwise the peer itself. The last entry is
// the one our proxy added; earlier ones come from the client and prove nothing.
func (s *Server) withClientIP(r *http.Request) *http.Request {
	xff := r.Header.Values("X-Forwarded-For")
	if len(xff) == 0 || !s.trustedProxy(clientIP(r)) {
		return r
	}
	parts := strings.Split(xff[len(xff)-1], ",")
	a, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), clientIPKey{}, a.Unmap().String()))
}

func (s *Server) trustedProxy(peer string) bool {
	a, err := netip.ParseAddr(peer)
	if err != nil {
		return false
	}
	a = a.Unmap()
	if s.localTailscaleServe() && a.IsLoopback() {
		return true
	}
	for _, p := range s.cfg.Proxy.Trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (s *Server) localTailscaleServe() bool {
	if s.cfg.TailscaleServe {
		return true
	}
	if s.reg != nil {
		if h, _, err := s.reg.Get(context.Background(), host.LocalID); err == nil {
			if ts, ok := h.(interface{ TailscaleServeEnabled() bool }); ok {
				return ts.TailscaleServeEnabled()
			}
		}
	}
	return false
}

func validHostStacksDir(e host.Entry, dir string) bool {
	if dir == "" {
		return true
	}
	for _, d := range e.StacksDirs {
		if d.Path == dir {
			return true
		}
	}
	return e.StacksDir != "" && e.StacksDir == dir
}

func (s *Server) resolveDefaultStacksDir(ctx context.Context, hostID string, e host.Entry) string {
	if s.store != nil {
		if v, err := s.store.GetSetting(ctx, store.DefaultStacksDirKey(hostID)); err == nil && v != "" && validHostStacksDir(e, v) {
			return v
		}
	}
	if e.StacksDir != "" {
		return e.StacksDir
	}
	if len(e.StacksDirs) > 0 {
		return e.StacksDirs[0].Path
	}
	return ""
}

func (s *Server) resolveCreateDir(ctx context.Context, hostID, reqDir string) string {
	reqDir = strings.TrimSpace(reqDir)
	if reqDir != "" {
		return reqDir
	}
	if s.reg == nil {
		return ""
	}
	_, entry, err := s.reg.Get(ctx, hostID)
	if err != nil {
		return ""
	}
	def := s.resolveDefaultStacksDir(ctx, hostID, entry)
	if def != "" && def != entry.StacksDir {
		return def
	}
	return ""
}

// spa serves the embedded UI and falls back to index.html for client routes.
func spa(dist fs.FS) http.Handler {
	files := http.FileServerFS(dist)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if p == "" {
			p = "index.html"
		}
		if _, err := fs.Stat(dist, p); err != nil {
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			p = "index.html"
		}
		if strings.HasPrefix(p, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "no-cache")
		}
		files.ServeHTTP(w, r)
	})
}
