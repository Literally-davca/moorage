package api

import (
	"net/http"
	"time"
)

// slaReport downloads one month as JSON or Markdown.
func (s *Server) slaReport(w http.ResponseWriter, r *http.Request) {
	month := r.URL.Query().Get("month")
	if month == "" {
		month = time.Now().Format("2006-01")
	}
	rep, err := s.mon.BuildReport(r.Context(), month, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if viewerReq(r) {
		for i := range rep.Checks {
			for j := range rep.Checks[i].Incidents {
				rep.Checks[i].Incidents[j].Cause = maskViewerText(rep.Checks[i].Incidents[j].Cause, nil)
			}
		}
	}
	if r.URL.Query().Get("format") == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="moorage-report-`+rep.Month+`.md"`)
		w.Write([]byte(rep.Markdown())) //nolint:errcheck // client went away
		return
	}
	writeJSON(w, http.StatusOK, rep)
}

func (s *Server) slaSchedule(w http.ResponseWriter, r *http.Request) {
	sched, err := s.mon.ReportSchedule(r.Context())
	if err != nil {
		s.engErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sched)
}

func (s *Server) saveSLASchedule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ChannelID int64 `json:"channelId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.ChannelID != 0 {
		if _, err := s.store.ChannelByID(r.Context(), in.ChannelID); err != nil {
			writeErr(w, http.StatusBadRequest, "Channel not found.")
			return
		}
	}
	if err := s.mon.SetReportChannel(r.Context(), in.ChannelID, time.Now()); err != nil {
		s.engErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
