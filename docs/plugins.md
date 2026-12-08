# WASM plugins

Own notification channels and checks as WebAssembly (WASI command) modules, run on the hub with
[wazero](https://wazero.io). Upload them under **Settings → Notifications → Plugins** (admins, from the
web interface only). A new upload is off until you turn it on.

## Sandbox

No files, no environment, no arguments. Module up to 10 MB, memory 32 MB, one run at most 10 s, four
runs at a time. The only way out is the host function `moorage.http`, limited to the addresses listed
for the plugin (`host` or `host:port`), without redirects, never to link-local or cloud metadata
addresses.

## Contract

JSON on stdin, JSON on stdout.

| Use | Input | Output |
|---|---|---|
| Channel | `{"type":"notify","status","event","sender","title","text","fields","logs","url","config":{"url","token","chatId"}}` | `{"ok":true}` or `{"error":"…"}` |
| Check | `{"type":"check","target":"…"}` | `{"status":"up"\|"down"\|"unknown","message":"…","latencyMs":12}` |

A module that traps, times out or prints something else is a failed delivery (retried like any other)
or an **unknown** check, which never alerts.

`moorage.http(reqPtr, reqLen, resPtr, resCap) i32` reads `{"method","url","headers","body"}` from
memory and writes `{"status","body","error"}`; it returns the number of bytes written or `-1`.

## Example

```sh
GOOS=wasip1 GOARCH=wasm go build -o example.wasm ./examples/wasm-plugin
```
