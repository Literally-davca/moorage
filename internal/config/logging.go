package config

import (
	"io"
	"log/slog"
	"os"
	"strings"
)

// NewLogger builds the process logger from MOORAGE_LOG_LEVEL (debug, info, warn, error;
// default info) and MOORAGE_LOG_FORMAT (text, json; default text) (M18I). Unknown values
// fall back to the default and are returned as warnings to log once the logger exists.
func NewLogger(w io.Writer) (*slog.Logger, []string) {
	level, format, warns := parseLogEnv(os.LookupEnv)
	opts := &slog.HandlerOptions{Level: level}
	var h slog.Handler = slog.NewTextHandler(w, opts)
	if format == "json" {
		h = slog.NewJSONHandler(w, opts)
	}
	return slog.New(h), warns
}

func checkLogEnv(lookup func(string) (string, bool)) []string {
	_, _, warns := parseLogEnv(lookup)
	return warns
}

func parseLogEnv(lookup func(string) (string, bool)) (slog.Level, string, []string) {
	var warns []string
	level := slog.LevelInfo
	rawLvl, _ := lookup("MOORAGE_LOG_LEVEL")
	switch v := strings.ToLower(cleanEnv(rawLvl)); v {
	case "", "info":
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		warns = append(warns, "MOORAGE_LOG_LEVEL="+v+" is unknown (use debug, info, warn or error); using info")
	}
	format := "text"
	rawFmt, _ := lookup("MOORAGE_LOG_FORMAT")
	switch v := strings.ToLower(cleanEnv(rawFmt)); v {
	case "", "text":
	case "json":
		format = "json"
	default:
		warns = append(warns, "MOORAGE_LOG_FORMAT="+v+" is unknown (use text or json); using text")
	}
	return level, format, warns
}
