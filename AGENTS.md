# Moorage

Self-hosted Docker Compose stack manager, live log viewer, and uptime monitor built as a compact Go binary (`cmd/`, `internal/`) with an embedded Svelte UI (`web/`).

## Workflow
- This repo uses `.devmap/`. Run `devmap status` before reading code and finish tasks with `devmap set-status <id> review ...` followed by `devmap sync && devmap check`.
- Check `PLAN.md`, `ROADMAP.md`, `SECURITY.md`, and `.interface-design/system.md` before designing new features or UI changes.

## Commands
- Go tests: `go test ./...`
- Go build: `go build ./...`
- Frontend typecheck: `cd web && npm run check`
- Frontend build: `cd web && npm run build`
- Frontend dev server: `cd web && npm run dev`

## Guardrails
- Keep the core binary small (< 100 MB PSS RAM). Specialized third-party integrations belong in the sibling `moorage-addons` repo, not core.
- Preserve security invariants: one-time setup token, argon2id + mandatory TOTP, mTLS agent connections, read-only agent enforcement, and atomic compose/`.env` saves.
- Maintain Podman 5 (rootful and rootless) compatibility alongside Docker Compose v5 Go SDK.
