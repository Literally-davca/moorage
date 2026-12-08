package tui

import (
	"strings"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
)

func decodeRuneInString(s string) (rune, int) {
	return utf8.DecodeRuneInString(s)
}

// Moorage "calm harbor" ANSI 24-bit palette.
const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[2m"
	ansiReverse = "\x1b[7m"
)

// vars so that a theme can replace them (custom.go)
var (
	fgFoam  = "\x1b[38;2;241;245;249m"
	fgMist  = "\x1b[38;2;148;163;184m"
	fgHaze  = "\x1b[38;2;100;116;139m"
	fgBuoy  = "\x1b[38;2;56;189;248m"
	fgGreen = "\x1b[38;2;52;211;153m"
	fgAmber = "\x1b[38;2;251;191;36m"
	fgRed   = "\x1b[38;2;248;113;113m"
	bgSel   = "\x1b[48;2;30;41;59m"
	bgBar   = "\x1b[48;2;15;23;42m"
)

// csiLen returns the byte length of an ANSI CSI escape sequence starting at s[0],
// or 0 if s does not start with a CSI sequence.
func csiLen(s string) int {
	if len(s) < 2 || s[0] != '\x1b' || s[1] != '[' {
		return 0
	}
	for i := 2; i < len(s); i++ {
		if s[i] >= 0x40 && s[i] <= 0x7e {
			return i + 1
		}
	}
	return len(s)
}

// visibleWidth measures the display column width of s, ignoring ANSI CSI escape sequences.
func visibleWidth(s string) int {
	w := 0
	for i := 0; i < len(s); {
		if n := csiLen(s[i:]); n > 0 {
			i += n
			continue
		}
		r, size := decodeRuneInString(s[i:])
		w += runewidth.RuneWidth(r)
		i += size
	}
	return w
}

func padRight(s string, w int) string {
	if w <= 0 {
		return ""
	}
	sw := visibleWidth(s)
	if sw <= w {
		return s + strings.Repeat(" ", w-sw)
	}
	// Truncate to w-1 visible columns + "…", preserving ANSI escape sequences and
	// resetting formatting at the end if any ANSI escape was present.
	var b strings.Builder
	cur := 0
	hasANSI := false
	limit := w - 1
	for i := 0; i < len(s); {
		if n := csiLen(s[i:]); n > 0 {
			b.WriteString(s[i : i+n])
			hasANSI = true
			i += n
			continue
		}
		r, size := decodeRuneInString(s[i:])
		rw := runewidth.RuneWidth(r)
		if cur+rw > limit {
			break
		}
		b.WriteRune(r)
		cur += rw
		i += size
	}
	b.WriteString("…")
	cur++
	if cur < w {
		b.WriteString(strings.Repeat(" ", w-cur))
	}
	if hasANSI {
		b.WriteString(ansiReset)
	}
	return b.String()
}

func statusColor(status string) string {
	switch status {
	case "up", "running", "ok", "healthy":
		return fgGreen
	case "degraded", "pending", "warning", "maintenance", "restarting":
		return fgAmber
	case "down", "exited", "dead", "failed", "error":
		return fgRed
	case "stopped", "inactive", "paused":
		return fgHaze
	default:
		return fgMist
	}
}

func statusGlyph(status string) string {
	switch status {
	case "up", "running", "healthy":
		return "●"
	case "degraded", "pending", "maintenance", "restarting":
		return "◐"
	case "down", "exited", "dead", "failed":
		return "✖"
	default:
		return "○"
	}
}
