package monitor

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"moorage/internal/wasmplug"
)

// KindPlugin is a check answered by an uploaded WASM module.
const KindPlugin = "plugin"

// probePlugin: the module says up, down or unknown. A module that fails says nothing about
// the service, so that is unknown too and never alerts.
func probePlugin(ctx context.Context, target string, st Settings) Outcome {
	unknown := func(msg string) Outcome { return Outcome{Unknown: true, Msg: msg} }
	out, err := wasmplug.Invoke(ctx, st.Plugin, map[string]any{"type": "check", "target": target})
	if err != nil {
		return unknown(err.Error())
	}
	var res struct {
		Status    string `json:"status"`
		Message   string `json:"message"`
		LatencyMS int    `json:"latencyMs"`
	}
	if json.Unmarshal(out, &res) != nil {
		return unknown("the plugin didn't answer with JSON")
	}
	msg := strings.ToValidUTF8(res.Message[:min(len(res.Message), 300)], "")
	o := Outcome{OK: res.Status == "up", Msg: msg}
	if res.LatencyMS > 0 {
		o.Latency = time.Duration(res.LatencyMS) * time.Millisecond
	}
	if res.Status != "up" && res.Status != "down" {
		o.Unknown = true
	}
	return o
}
