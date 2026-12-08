package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"moorage/internal/certcheck"
	"moorage/internal/monitor"
	"moorage/internal/store"
)

// Private certificate authorities and the trust settings of checks.

const maxCAs = 20

type caDTO struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Subject  string    `json:"subject"`
	NotAfter time.Time `json:"notAfter"`
}

func toCADTO(ca monitor.CA) caDTO {
	d := caDTO{ID: ca.ID, Name: ca.Name}
	if certs, err := certcheck.ParseCAs(ca.PEM); err == nil {
		d.Subject, d.NotAfter = certs[0].Subject.CommonName, certs[0].NotAfter
		for _, c := range certs {
			if c.NotAfter.Before(d.NotAfter) {
				d.NotAfter = c.NotAfter
			}
		}
	}
	return d
}

func (s *Server) listCAs(w http.ResponseWriter, r *http.Request) {
	cas, err := monitor.CAs(r.Context(), s.store)
	if err != nil {
		s.engErr(w, err)
		return
	}
	out := make([]caDTO, 0, len(cas))
	for _, ca := range cas {
		out = append(out, toCADTO(ca))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) addCA(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
		PEM  string `json:"pem"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 60 {
		writeErr(w, http.StatusBadRequest, "Give the authority a name of 1–60 characters.")
		return
	}
	if len(in.PEM) > 64<<10 {
		writeErr(w, http.StatusBadRequest, "That is too large for a CA certificate.")
		return
	}
	if _, err := certcheck.ParseCAs(in.PEM); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	cas, err := monitor.CAs(r.Context(), s.store)
	if err != nil {
		s.engErr(w, err)
		return
	}
	if len(cas) >= maxCAs {
		writeErr(w, http.StatusBadRequest, "At most 20 authorities. Remove one first.")
		return
	}
	ca := monitor.CA{ID: store.NewPushToken()[5:17], Name: in.Name, PEM: strings.TrimSpace(in.PEM)}
	if err := monitor.SaveCAs(r.Context(), s.store, append(cas, ca)); err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toCADTO(ca))
}

func (s *Server) deleteCA(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	checks, err := s.store.Checks(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	var used []string
	for _, c := range checks {
		if monitor.ParseSettings(c.Settings).CAID == id {
			used = append(used, c.Name)
		}
	}
	if len(used) > 0 {
		writeErr(w, http.StatusConflict, "Used by these checks: "+strings.Join(used, ", ")+".")
		return
	}
	cas, err := monitor.CAs(r.Context(), s.store)
	if err != nil {
		s.engErr(w, err)
		return
	}
	cas = slices.DeleteFunc(cas, func(c monitor.CA) bool { return c.ID == id })
	if err := monitor.SaveCAs(r.Context(), s.store, cas); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// validateTrust normalises the milestones, the chosen CA and the pinned certificate.
func (s *Server) validateTrust(ctx context.Context, in *checkInput) error {
	st := &in.Settings
	if len(st.WarnDays) > 0 {
		days := slices.Clone(st.WarnDays)
		sort.Sort(sort.Reverse(sort.IntSlice(days)))
		days = slices.Compact(days)
		if len(days) > 8 || days[0] > 365 || days[len(days)-1] < 1 {
			return errors.New("Warn at up to 8 points between 1 and 365 days before the end, for example 14, 7, 3, 1.")
		}
		st.WarnDays = days
	}
	pin, err := certcheck.NormalizePin(st.CertPin)
	if err != nil {
		return err
	}
	st.CertPin = pin
	if st.CAID != "" {
		cas, err := monitor.CAs(ctx, s.store)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(cas, func(c monitor.CA) bool { return c.ID == st.CAID }) {
			return errors.New("That certificate authority no longer exists.")
		}
	}
	return nil
}
