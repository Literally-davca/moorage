# Moorage CLI, Headless Mode & Interactive TUI

The `moorage` binary provides both the server (`all-in-one`, `hub`, `agent`) and a full CLI & interactive terminal UI (`moorage cli`) backed by the same hub REST/WebSocket API as the web interface.

---

## 1. Headless CLI-Only Mode (`MOORAGE_WEB_UI=false`)

By default in bare binary deployments:

- If `MOORAGE_LISTEN` is **unset**, empty, or `"off"` (and `MOORAGE_WEB_UI` is not set to `true`), Moorage automatically starts with **`MOORAGE_WEB_UI=false`**: no HTTP port is opened, OIDC is disabled, and the hub listens only on a private local Unix domain socket.
- Setting `MOORAGE_WEB_UI=false` explicitly disables the web UI listener even if `MOORAGE_LISTEN` is configured.
- Setting `MOORAGE_LISTEN=:5080` (for example in the official `Dockerfile` image environment) keeps `MOORAGE_WEB_UI=true`, so existing Docker/Compose installs preserve `:5080` across upgrades.

### Local Unix Domain Socket

- Controlled by `MOORAGE_SOCKET` (default: `<MOORAGE_DATA_DIR>/moorage.sock`, permissions `0600`).
- Local CLI invocations (`moorage stacks ls`, `moorage cli`, etc.) automatically auto-discover `<MOORAGE_DATA_DIR>/moorage.sock` (default `/data/moorage.sock`) and authenticate locally as `cli:local` with `admin` role—no password or token required for local host root/service users with socket access.
- On **Windows**, Unix domain sockets are not used; connect over HTTP(S) using `--url` + `--token` (`MOORAGE_URL` + `MOORAGE_TOKEN`).

### Running `moorage` on the Docker host (Moorage in a container)

The image links `/usr/local/bin/moorage` to `/moorage`, so the CLI works inside the container right away and uses the container's own socket as admin `cli:local`:

```sh
docker compose exec moorage moorage stacks ls      # in the folder of Moorage's compose.yaml
docker exec -it <container-name> moorage cli       # full-screen TUI
```

To type just `moorage …` on the host, install it once with [`scripts/install-cli.sh`](../scripts/install-cli.sh):

```sh
curl -fsSL https://raw.githubusercontent.com/Literally-davca/moorage/main/scripts/install-cli.sh | sh
moorage stacks ls
```

The script has two modes:

| Mode | What it installs | Connects through | Needs |
|---|---|---|---|
| **Docker wrapper** (default) | a small `/usr/local/bin/moorage` script that runs `docker exec` into the Moorage container (found by its compose service `moorage`, or `--container NAME` / `MOORAGE_CONTAINER`) | the container's local socket, as admin | `docker` on the host (root or the `docker` group); no socket mount, no token |
| **Native binary** (`… \| sh -s -- --native`) | the static `moorage-linux-<arch>` from GitHub Releases, checked against the release's `SHA256SUMS` | `MOORAGE_SOCKET=<Moorage data dir on the host>/moorage.sock` (bind-mount `/data`, e.g. `./data:/data`; a named volume lives under `/var/lib/docker/volumes/<volume>/_data`), or `MOORAGE_URL` + `MOORAGE_TOKEN` | read/write access to the socket (`0600`, usually root), or an API token |

The wrapper passes `-it` only when both stdin and stdout are a terminal, so `moorage stacks ls --json | jq` and cron jobs work too. Options: `--prefix DIR` (default `/usr/local/bin`; uses `sudo` when the folder isn't writable), `--version vX.Y.Z` for the native binary, `MOORAGE_REPO=owner/name` for a fork.

---

## 2. Remote Access & Bearer API Tokens

To run CLI/TUI commands against a remote Moorage hub (or from Windows), create an API token:

1. In the Web UI, open **Account → API tokens (CLI & remote access)** (admins only) or via local CLI run:
   ```sh
   moorage token create laptop-cli --role admin --scope admin --expires 90
   ```
2. Token secrets start with `mrg_` and are stored only as SHA-256 hashes in the `api_tokens` SQLite table. The plaintext secret is displayed **once** upon creation.
3. Scopes:
   - `read`: read-only GET endpoints and status/logs streams
   - `deploy`: stack lifecycle operations (`up`, `down`, `restart`, `stop`, `start`, `pull`, `update`, `rollback`, compose edits, check tests)
   - `admin`: full administrative access (templates, hosts, backups, maintenance, system updates, tokens)
   - `viewer` role tokens are automatically restricted to `read` scope.

### Connecting from a Remote Machine

```sh
export MOORAGE_URL="https://moorage.example.com"
export MOORAGE_TOKEN="mrg_..."
moorage stacks ls
moorage cli
```

### Profiles for more than one hub

Profiles live in `~/.config/moorage/config.json` (`$XDG_CONFIG_HOME` is respected), written with permissions `0600`.

```sh
moorage config add home --url https://moorage.home.example --token mrg_...
moorage config add work --url https://moorage.work.example --token-env WORK_MOORAGE_TOKEN
moorage config use work              # current profile for the next commands
moorage --profile home stacks ls     # one command against another hub
moorage config list                  # never prints tokens
moorage config remove work
```

`--token-env` stores only the name of a variable. A stored token is plain text in the file, and `--token` on the command line stays in your shell history. Flags and `MOORAGE_*` variables always win over a profile, and a profile's token is never sent to a different address.

### Keys and colors of `moorage cli`

A `tui` section in the same file:

```json
{
  "tui": {
    "theme": "high-contrast",
    "colors": { "buoy": "#ff8800" },
    "keys": { "quit": "x", "refresh": "F" }
  }
}
```

- `theme`: `default`, `high-contrast` or `no-color`.
- `colors`: `foam`, `mist`, `haze`, `buoy`, `green`, `amber`, `red`, `selection`, `bar`, each `#rrggbb`.
- `keys`: `move-up`, `move-down`, `filter`, `host`, `up`, `down`, `restart`, `stop`, `pull`, `update`, `refresh` (also rollback in a diff), `assistant`, `help`, `quit`. One character each; `1`-`5` and Space are taken.

An unknown action or two actions on one key shows a warning in the footer and keeps the default keys. `Ctrl+C` always quits.

Global flags override environment variables:

- `--url <url>` (`MOORAGE_URL`) — remote hub HTTP(S) base URL
- `--token <token>` (`MOORAGE_TOKEN`) — `Bearer` API token (`mrg_...`)
- `--socket <path>` (`MOORAGE_SOCKET`) — explicit Unix socket path
- `--data-dir <dir>` (`MOORAGE_DATA_DIR`) — data directory used to locate `moorage.sock`
- `--profile <name>` — use a saved profile instead of the current one
- `-H, --host <host-id>` — target host ID (defaults to local/first connected host)
- `--json` — machine-readable JSON output
- `-q, --quiet` — minimal ID/name output
- `-y, --yes` — skip interactive confirmation prompts

---

## 3. Core Command Reference

### Stacks & Live Operations
- `moorage stacks list|ls` — list stacks with status and Coolify resolved display names
- `moorage stacks status <name>` — inspect stack containers, health, ports, Coolify metadata & URLs
- `moorage stacks up <name>` / `down` / `restart` / `stop` / `start` / `pull` / `update` — live-streamed Compose operations
- `moorage stacks delete <name>` (`rm`) — delete a managed stack
- `moorage stacks logs [stack]` — live or historical logs (`-f` follow, container/regex filters)
- `moorage stacks stats <stack>` — container CPU/memory/network stats

### Compose, Linter & Clean Mode
- `moorage compose get <stack>` — print current `compose.yaml` (and `.env` with `--env`)
- `moorage compose set <stack>` — upload updated `compose.yaml` / `.env` from file or stdin
- `moorage compose edit <stack>` — open `$EDITOR` on `compose.yaml` and upload changes cleanly
- `moorage compose validate <stack-or-file>` — validate via hub or offline (`--local`) using `internal/lint`
- `moorage compose lint <stack>` — inspect warnings/tips (`latest-tag`, `no-mem-limit`, `no-healthcheck`, missing vars)
- `moorage compose clean [file]` — strip blank lines/comments using Moorage Clean mode semantics (works offline)

### History, Diffs, Rollback & Deleted Stack Restore
- `moorage history list|ls <stack>` — list git versions of a stack
- `moorage history show <stack> <hash>` — print the files (compose.yaml, .env) of a revision
- `moorage history diff <stack> <hash>` — what that revision changed against the previous one
- `moorage history diff <stack> <hashA> <hashB|live>` — compare two revisions, or a revision with the files on disk now
- Short hashes from `history list` work everywhere; an older agent that does not send revision files answers `show` and two-revision `diff` with "agent too old".
- `moorage rollback <stack> <hash>` — restore version and deploy
- `moorage restore list|ls` — list soft-deleted stacks still recoverable from git history
- `moorage restore stack <name> <hash>` — restore deleted stack files (and optionally deploy)

### Offline Docker Run Converter
- `moorage convert <docker run ...>` — converts `docker run` arguments into Compose YAML offline (no hub connection required)

### Templates, Monitoring, Updates, Dependencies, Hosts, Backups & System
- `moorage templates list|ls` · `inspect <source>/<id>` · `deploy <source>/<id>`
- `moorage checks list|ls` · `get <id>` · `test <id>` · `pause <id>` · `resume <id>` · `delete|rm <id>`
- `moorage maintenance list|ls` · `create` · `delete|rm <id>`
- `moorage updates list|ls` · `check [stack]` · `apply <stack>` · `rollback <stack>`
- `moorage deps list|ls` · `detect` · `add <from-stack> <to-stack>` · `remove <from-stack> <dep-id>`
- `moorage hosts list|ls` · `info` · `pair <name>` · `remove <host-id>` · `prune`
- `moorage backup export` · `preview <file.mbk>` · `restore <file.mbk>`
- `moorage system status` · `update` · `rollback <node>`
- `moorage token list|ls` · `create <name>` · `delete|rm|revoke <id>`
- `moorage audit`
- `moorage ask [question]` – the AI assistant in the terminal (see below)

### Assistant (`moorage ask`)

The same assistant, tools and limits as the web panel (the add-on must be on).

- `moorage ask "why is app restarting?"` streams one answer; `--stack app` gives it context.
- `moorage ask` without a question opens an interactive chat: `Ctrl+C` stops the answer, `Ctrl+D` or `exit` leaves.
- Piped text is attached with passwords and tokens masked: `docker logs app 2>&1 | tail -100 | moorage ask "why?"` (the last 24 KiB).
- Proposed changes are shown as a diff with `Apply? [y/N]`. There is no `--yes` for them; without a terminal (pipes, `--json`) they are only printed.
- `--allow logs,audit` lets it read those without asking; `--json` prints the answer and proposals; `--provider` / `--model` for admins.
- Tokens: a `read` or `deploy` token chats as a viewer (no Auto changes, nothing to apply); applying proposals needs an `admin` token.
- Exit codes: `0` answer, `2` assistant off or the monthly token limit reached, `1` other errors.

---

## 4. Interactive TUI (`moorage cli` / `moorage tui`)

`moorage cli` launches a full-screen `lazydocker`-style terminal interface built directly on `github.com/moby/term` and `github.com/mattn/go-runewidth` with zero extra runtime dependencies:

- **Left pane:** stack list for the active host (showing Coolify decoded project/display names and live stack health badges)
- **Right pane tabs (`1`–`5`):**
  - `1`: **Containers** & resource summary
  - `2`: **Logs** (live streamed stack logs)
  - `3`: **Compose & Env**
  - `4`: **History** (`Enter` shows what the highlighted revision changed; `R` in that view rolls back and deploys after a confirmation; `Esc` closes it)
  - `5`: **Checks** of the selected stack only (with `Space` toggle pause/resume); checks without a stack are in `moorage checks ls`

### Keybindings

| Key | Action |
|---|---|
| `Tab` | Switch focus between stack list and main pane |
| `↑`/`↓`, `j`/`k` | Move cursor |
| `PgUp`/`PgDn` | Scroll right pane |
| `1`–`5` | Switch detail tab |
| `Enter` | Select stack / focus right pane (on History: show the revision diff) |
| `Esc` | Close the revision diff |
| `/` | Filter stacks (`Enter` confirm, `Esc` cancel) |
| `H` | Open host selector modal |
| `u` / `d` / `r` / `s` / `p` / `U` | Confirm & run `up` / `down` / `restart` / `stop` / `pull` / `update` |
| `Space` | Pause / resume selected check (on Checks tab) |
| `R` / `Ctrl+R` | Refresh stacks & details (`R` in a revision diff: rollback & deploy) |
| `a` | Assistant panel: selected stack as context, `Enter` sends, `y` / `n` decides a proposal, `Esc` closes (side pane from 120 columns, full screen below) |
| `?` | Toggle help overlay |
| `q` | Quit |

---

## 5. Shell Completions (`bash`, `zsh`, `fish`, `powershell`)

`moorage completion` generates shell completions for subcommands, flags, and live server resources (stack names, host IDs, check IDs, and git version hashes).

`scripts/install-cli.sh` detects your `$SHELL` (`bash`, `zsh`, `fish`) and installs the completion file automatically. To set it up manually:

```sh
# Bash (requires bash-completion)
moorage completion bash > ~/.local/share/bash-completion/completions/moorage

# Zsh (ensure ~/.local/share/zsh/site-functions is in $fpath before compinit)
moorage completion zsh > ~/.local/share/zsh/site-functions/_moorage

# Fish
moorage completion fish > ~/.config/fish/completions/moorage.fish

# PowerShell
moorage completion powershell | Out-String | Invoke-Expression
```

When using the Docker wrapper installed by `scripts/install-cli.sh`, `moorage __complete …` automatically runs `docker exec -i` without `-t`, so tab completion works against the container seamlessly. Dynamic completions time out silently after 2 s if the hub is unreachable.
