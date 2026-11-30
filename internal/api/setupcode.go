package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"sort"
	"strings"

	"moorage/internal/engine"
	"moorage/internal/host"
	"moorage/internal/templates"
)

// First-run setup code extraction from live container logs (M23 item 14).
// Reads at most the last 500 lines live on demand for admins; extracted values are never stored,
// logged, audited or exposed to viewers.

const setupCodeTailLines = 500

type setupMatcher struct {
	service    string
	imageHints []string
	label      string
	re         *regexp.Regexp
	multiline  bool
}

var builtinSetupRules = []setupMatcher{
	{
		imageHints: []string{"moorage"},
		label:      "Moorage setup token",
		re:         regexp.MustCompile(`setup_token="?([A-Za-z0-9._-]+)"?`),
	},
	{
		imageHints: []string{"moorage"},
		label:      "Moorage setup token",
		re:         regexp.MustCompile(`"setup_token"\s*:\s*"([^"]+)"`),
	},
	{
		imageHints: []string{"pihole/pihole"},
		label:      "Pi-hole admin password",
		re:         regexp.MustCompile(`(?i)(?:random\s+)?password(?:\s+set\s+to)?:\s*(\S+)`),
	},
	{
		imageHints: []string{"qbittorrent"},
		label:      "Temporary password",
		re:         regexp.MustCompile(`(?i)temporary password[^:]*:\s*(\S+)`),
	},
	{
		imageHints: []string{"jenkins/jenkins"},
		label:      "Initial admin password",
		re:         regexp.MustCompile(`(?i)initial admin password[^:]*:\s*(\S+)`),
	},
	{
		imageHints: []string{"jenkins/jenkins"},
		label:      "Initial admin password",
		re:         regexp.MustCompile(`(?i)proceed to installation:\s+([A-Za-z0-9]{16,64})`),
		multiline:  true,
	},
}

type setupCodeResponse struct {
	Found    bool   `json:"found"`
	Label    string `json:"label,omitempty"`
	Code     string `json:"code,omitempty"`
	Service  string `json:"service,omitempty"`
	ImageKey string `json:"imageKey,omitempty"`
	URL      string `json:"url,omitempty"`
}

func (s *Server) getStackSetupCode(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	ctx := r.Context()
	hostID, name := r.PathValue("host"), r.PathValue("name")
	st, err := h.GetStack(ctx, name)
	if err != nil {
		s.engErr(w, err)
		return
	}
	running := runningContainers(st.Containers)
	if len(running) == 0 {
		writeJSON(w, http.StatusOK, setupCodeResponse{})
		return
	}
	imageKey := setupImageKey(running)
	if done, err := s.store.IsSetupDone(ctx, hostID, name, imageKey); err == nil && done {
		writeJSON(w, http.StatusOK, setupCodeResponse{})
		return
	}
	rules := s.stackSetupRules(ctx, hostID, name, running)
	if len(rules) == 0 {
		writeJSON(w, http.StatusOK, setupCodeResponse{})
		return
	}
	lines, ok := readRecentStackLogs(ctx, h, name, setupCodeTailLines)
	if !ok || len(lines) == 0 {
		writeJSON(w, http.StatusOK, setupCodeResponse{})
		return
	}
	matchedRule, matchedLine, code := matchSetupCode(rules, running, lines)
	if code == "" {
		writeJSON(w, http.StatusOK, setupCodeResponse{})
		return
	}
	svc := serviceOfLine(running, matchedLine, matchedRule.service)
	svcURL := s.setupServiceURL(ctx, hostID, h, &st, svc)
	writeJSON(w, http.StatusOK, setupCodeResponse{
		Found:    true,
		Label:    matchedRule.label,
		Code:     code,
		Service:  svc,
		ImageKey: imageKey,
		URL:      svcURL,
	})
}

func (s *Server) doneStackSetupCode(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.hostOf(w, r, true); !ok {
		return
	}
	var req struct {
		ImageKey string `json:"imageKey"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	hostID, name := r.PathValue("host"), r.PathValue("name")
	if strings.TrimSpace(req.ImageKey) == "" || len(req.ImageKey) > 256 {
		writeErr(w, http.StatusBadRequest, "imageKey is required.")
		return
	}
	setAuditStack(r, name)
	if err := s.store.MarkSetupDone(r.Context(), hostID, name, req.ImageKey); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func runningContainers(ctrs []engine.Container) []engine.Container {
	var out []engine.Container
	for _, c := range ctrs {
		if strings.EqualFold(c.State, "running") {
			out = append(out, c)
		}
	}
	return out
}

func setupImageKey(running []engine.Container) string {
	parts := make([]string, 0, len(running))
	for _, c := range running {
		svc := strings.TrimSpace(c.Service)
		if svc == "" {
			svc = strings.TrimSpace(c.Name)
		}
		parts = append(parts, svc+"="+strings.TrimSpace(c.Image))
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	return hex.EncodeToString(sum[:16])
}

func (s *Server) stackSetupRules(ctx context.Context, hostID, name string, running []engine.Container) []setupMatcher {
	var out []setupMatcher
	if src, tplID, ok, err := s.store.StackTemplateOf(ctx, hostID, name); err == nil && ok && s.tpl != nil {
		if tpl, _, err := s.tpl.Get(ctx, src, tplID); err == nil {
			for _, tr := range tpl.Setup {
				re := tr.Compiled()
				if re == nil {
					continue
				}
				lbl := tr.Label
				if lbl == "" {
					lbl = "Setup code"
				}
				out = append(out, setupMatcher{service: tr.Service, label: lbl, re: re})
			}
		}
	}
	for _, br := range builtinSetupRules {
		if anyContainerMatchesImage(running, br.imageHints) {
			out = append(out, br)
		}
	}
	return out
}

func anyContainerMatchesImage(ctrs []engine.Container, hints []string) bool {
	if len(hints) == 0 {
		return true
	}
	for _, c := range ctrs {
		if containerMatchesImage(c.Image, hints) {
			return true
		}
	}
	return false
}

func containerMatchesImage(img string, hints []string) bool {
	if len(hints) == 0 {
		return true
	}
	base := strings.ToLower(strings.TrimSpace(img))
	if idx := strings.LastIndex(base, "@"); idx >= 0 {
		base = base[:idx]
	}
	// Strip tag (:tag) from final path segment
	if slash := strings.LastIndex(base, "/"); slash >= 0 {
		if colon := strings.Index(base[slash:], ":"); colon >= 0 {
			base = base[:slash+colon]
		}
	} else if colon := strings.Index(base, ":"); colon >= 0 {
		base = base[:colon]
	}
	for _, h := range hints {
		h = strings.ToLower(h)
		if base == h || strings.HasSuffix(base, "/"+h) || (h == "qbittorrent" && (base == h || strings.HasSuffix(base, "/qbittorrent"))) || (h == "moorage" && (base == h || strings.HasSuffix(base, "/moorage"))) {
			return true
		}
	}
	return false
}

func readRecentStackLogs(ctx context.Context, h host.Host, stack string, n int) ([]engine.LogLine, bool) {
	if lq, ok := h.(host.LogQuerier); ok {
		var lines []engine.LogLine
		err := lq.QueryLogs(ctx, engine.LogOptions{Stack: stack, Tail: n, Follow: false}, func(l engine.LogLine) {
			lines = append(lines, l)
		})
		if err == nil {
			return lines, true
		}
		if !host.IsUnsupported(err) {
			return nil, false
		}
	}
	lines, err := h.TailLogs(ctx, stack, n)
	if err != nil {
		return nil, false
	}
	return lines, true
}

func matchSetupCode(rules []setupMatcher, running []engine.Container, lines []engine.LogLine) (setupMatcher, engine.LogLine, string) {
	byContainer := map[string]engine.Container{}
	for _, c := range running {
		if c.Name != "" {
			byContainer[c.Name] = c
		}
	}
	var bestRule setupMatcher
	var bestLine engine.LogLine
	var bestCode string
	bestIdx := -1

	for _, r := range rules {
		if r.multiline {
			joined := make([]string, len(lines))
			for i, l := range lines {
				joined[i] = l.Message
			}
			all := strings.Join(joined, "\n")
			matches := r.re.FindAllStringSubmatchIndex(all, -1)
			if len(matches) > 0 {
				m := matches[len(matches)-1]
				if len(m) >= 4 && m[2] >= 0 {
					lineIdx := strings.Count(all[:m[3]], "\n")
					if lineIdx >= bestIdx {
						if code := strings.TrimSpace(all[m[2]:m[3]]); code != "" {
							bestIdx = lineIdx
							bestRule = r
							if lineIdx < len(lines) {
								bestLine = lines[lineIdx]
							}
							bestCode = code
						}
					}
				}
			}
			continue
		}
		for idx, l := range lines {
			c, hasC := byContainer[l.Container]
			if r.service != "" {
				svc := c.Service
				if svc == "" && l.Container != "" {
					svc = l.Container
				}
				if svc != r.service && l.Container != r.service {
					continue
				}
			}
			if len(r.imageHints) > 0 && hasC && !containerMatchesImage(c.Image, r.imageHints) {
				continue
			}
			if m := r.re.FindStringSubmatch(l.Message); len(m) > 1 {
				if v := strings.TrimSpace(m[1]); v != "" && idx >= bestIdx {
					bestIdx = idx
					bestRule = r
					bestLine = l
					bestCode = v
				}
			}
		}
	}
	return bestRule, bestLine, bestCode
}

func serviceOfLine(running []engine.Container, line engine.LogLine, fallback string) string {
	for _, c := range running {
		if c.Name != "" && c.Name == line.Container && c.Service != "" {
			return c.Service
		}
	}
	if fallback != "" {
		return fallback
	}
	if len(running) == 1 && running[0].Service != "" {
		return running[0].Service
	}
	return ""
}

func (s *Server) setupServiceURL(ctx context.Context, hostID string, h host.Host, st *engine.Stack, service string) string {
	links := s.decorateStackLinks(ctx, hostID, h, st)
	for _, l := range links {
		if service != "" && l.Service == service && l.URL != "" {
			return l.URL
		}
	}
	for _, l := range links {
		if l.URL != "" {
			return l.URL
		}
	}
	if len(st.URLs) > 0 {
		return st.URLs[0]
	}
	return ""
}

// compileTemplateSetupRule is a test/helper alias keeping templates.SetupRule alignment clear.
var _ = templates.SetupRule{}
