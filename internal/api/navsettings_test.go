package api

import (
	"testing"
	"time"
)

func TestBackupState(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	at := func(h int) *remoteBackupLastStatus {
		return &remoteBackupLastStatus{At: now.Add(-time.Duration(h) * time.Hour), OK: true}
	}
	cases := []struct {
		name    string
		enabled bool
		last    *remoteBackupLastStatus
		want    navSectionState
	}{
		{"off", false, at(1), navSectionState{"Remote off", ""}},
		{"never", true, nil, navSectionState{"Never ran", "warn"}},
		{"failed", true, &remoteBackupLastStatus{At: now, OK: false}, navSectionState{"Last run failed", "bad"}},
		{"fresh", true, at(2), navSectionState{"2 h ago", "ok"}},
		{"stale", true, at(73), navSectionState{"3 d ago", "warn"}},
	}
	for _, c := range cases {
		if got := backupState(c.enabled, c.last, now); got != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}
