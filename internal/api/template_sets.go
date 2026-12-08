package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"moorage/internal/engine"
	"moorage/internal/lint"
	"moorage/internal/templates"
)

// Deploying a template set: this checks names, ports and disk for every member before the
// UI creates anything (through the normal create and up calls).

const setMinFree = 5 << 30 // below this the images are unlikely to fit

type setCheck struct {
	Members  []setMember `json:"members"`
	Problems []string    `json:"problems"`
	Warnings []string    `json:"warnings"`
}

type setMember struct {
	Template string `json:"template"`
	Name     string `json:"name"`
	Compose  string `json:"compose"`
	Env      string `json:"env"`
	Notes    string `json:"notes,omitempty"`
	Attach   string `json:"attachStack,omitempty"`
}

// POST /api/hosts/{host}/template-sets/check (admin)
func (s *Server) checkTemplateSet(w http.ResponseWriter, r *http.Request) {
	h, ok := s.hostOf(w, r, true)
	if !ok {
		return
	}
	var req struct {
		Source string                       `json:"source"`
		Set    string                       `json:"set"`
		Names  map[string]string            `json:"names"`
		Values map[string]map[string]string `json:"values"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	ctx, hostID := r.Context(), r.PathValue("host")
	cat, err := s.tpl.List(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	var set *templates.SetEntry
	for i := range cat.Sets {
		if cat.Sets[i].Source == req.Source && cat.Sets[i].ID == req.Set {
			set = &cat.Sets[i]
		}
	}
	if set == nil {
		writeErr(w, http.StatusNotFound, "That template set doesn't exist anymore.")
		return
	}
	stacks, err := h.ListStacks(ctx)
	if err != nil {
		s.engErr(w, err)
		return
	}
	taken := map[string]bool{}
	for _, st := range stacks {
		taken[st.Name] = true
	}

	out := setCheck{Members: []setMember{}, Problems: []string{}, Warnings: []string{}}
	ports := s.runningPorts(ctx, hostID, h, "")
	first := ""
	for i, id := range set.Templates {
		m := setMember{Template: id, Name: strings.TrimSpace(req.Names[id])}
		if m.Name == "" {
			m.Name = id
		}
		switch {
		case !templates.IDPattern.MatchString(m.Name):
			out.Problems = append(out.Problems, m.Name+": not a valid stack name.")
		case taken[m.Name]:
			out.Problems = append(out.Problems, "A stack called "+m.Name+" already exists (or is used twice here).")
		}
		taken[m.Name] = true
		if i == 0 {
			first = m.Name
		} else {
			m.Attach = first
		}
		t, _, err := s.tpl.Get(ctx, req.Source, id)
		if err != nil {
			out.Problems = append(out.Problems, id+": "+err.Error())
			continue
		}
		values := map[string]string{}
		for k, v := range req.Values[id] {
			values[k] = s.expandSharedSecrets(ctx, hostID, v)
		}
		res, err := templates.RenderWithOptions(t, values, templates.RenderOptions{AttachStack: m.Attach})
		var fe *templates.FieldError
		if errors.As(err, &fe) {
			out.Problems = append(out.Problems, fmt.Sprintf("%s: %s: %s.", m.Name, fe.Name, fe.Msg))
			continue
		}
		if err != nil {
			out.Problems = append(out.Problems, m.Name+": the template couldn't be rendered.")
			s.log.Error("template set: render", "template", id, "err", err)
			continue
		}
		m.Compose, m.Env, m.Notes = res.Compose, res.Env, res.Notes
		for _, is := range lint.Lint(ctx, m.Compose, m.Env, lint.Options{Name: m.Name, Running: ports}) {
			if is.Code == "port-taken" {
				out.Problems = append(out.Problems, m.Name+": "+is.Message)
			}
		}
		// the ports this member takes count for the ones after it
		if project, err := engine.LoadProject(ctx, m.Name, "", m.Compose, m.Env); err == nil {
			for _, svc := range project.Services {
				for _, p := range svc.Ports {
					if n, err := strconv.Atoi(p.Published); err == nil {
						ports = append(ports, lint.PortUse{IP: p.HostIP, Port: n, Proto: p.Protocol, Owner: m.Name})
					}
				}
			}
		}
		out.Members = append(out.Members, m)
	}

	if res := h.Info(ctx).Resources; res != nil {
		var free int64
		for _, d := range res.Disks {
			free = max(free, d.Free)
		}
		switch {
		case free > 0 && free < setMinFree:
			out.Problems = append(out.Problems, fmt.Sprintf("Only %s free on the disk; the set needs at least %s.", fmtBytes(free), fmtBytes(setMinFree)))
		case free > 0 && free < 4*setMinFree:
			out.Warnings = append(out.Warnings, fmt.Sprintf("Only %s free on the disk; %d new apps may not fit.", fmtBytes(free), len(set.Templates)))
		}
	}
	writeJSON(w, http.StatusOK, out)
}
