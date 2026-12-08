//go:build wasip1

// Example Moorage plugin, usable both as a notification channel and as a check.
//
//	GOOS=wasip1 GOARCH=wasm go build -o example.wasm ./examples/wasm-plugin
//
// Allow the host of the address in Settings, otherwise every request is refused.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"unsafe"
)

//go:wasmimport moorage http
func hostHTTP(reqPtr unsafe.Pointer, reqLen uint32, resPtr unsafe.Pointer, resCap uint32) int32

type response struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
	Error  string `json:"error"`
}

func call(method, url, body string) response {
	req, _ := json.Marshal(map[string]any{"method": method, "url": url, "body": body})
	buf := make([]byte, 32<<10)
	n := hostHTTP(unsafe.Pointer(&req[0]), uint32(len(req)), unsafe.Pointer(&buf[0]), uint32(len(buf)))
	var res response
	if n < 0 || json.Unmarshal(buf[:n], &res) != nil {
		res.Error = "no answer from Moorage"
	}
	return res
}

func main() {
	var in struct {
		Type   string `json:"type"` // "notify" or "check"
		Title  string `json:"title"`
		Text   string `json:"text"`
		Target string `json:"target"`
		Config struct {
			URL string `json:"url"`
		} `json:"config"`
	}
	raw, _ := io.ReadAll(os.Stdin)
	if err := json.Unmarshal(raw, &in); err != nil {
		fmt.Fprintln(os.Stderr, "bad input:", err)
		os.Exit(1)
	}
	var out map[string]any
	switch in.Type {
	case "notify":
		res := call("POST", in.Config.URL, in.Title+"\n"+in.Text)
		switch {
		case res.Error != "":
			out = map[string]any{"error": res.Error}
		case res.Status >= 300:
			out = map[string]any{"error": fmt.Sprintf("the service answered %d", res.Status)}
		default:
			out = map[string]any{"ok": true}
		}
	case "check":
		res := call("GET", in.Target, "")
		switch {
		case res.Error != "":
			out = map[string]any{"status": "unknown", "message": res.Error}
		case res.Status >= 400:
			out = map[string]any{"status": "down", "message": fmt.Sprintf("answered %d", res.Status)}
		default:
			out = map[string]any{"status": "up", "message": fmt.Sprintf("answered %d", res.Status)}
		}
	}
	json.NewEncoder(os.Stdout).Encode(out) //nolint:errcheck
}
