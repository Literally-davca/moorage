# Widgets & External Integrations

Moorage provides read-only external widget endpoints and an in-app **Widget Builder** (**Settings → Integrations**) without iframes or relaxing Content-Security-Policy headers.

## Summary JSON Endpoint (`GET /api/integrations/summary`)

Returns live host, stack, check, image update and host-metric summaries (never Compose files, `.env` values or secrets).

### Authentication (Widget Token)

- Generate a dedicated **Widget token** (`mwg_...`) in **Settings → Integrations**.
- Only its SHA-256 digest is persisted.
- Pass it via `Authorization: Bearer <token>`.
- Widget tokens can read **only** `GET /api/integrations/summary` and are rejected on all other API endpoints.
- An API token with the `admin` role (any scope) or an admin session can read it too. Viewers cannot.

### Status Fields

- `stacks[].state` is `running`, `partial` or `stopped`; `stacks[].status` is the precise `up`, `degraded` (partly running or unhealthy), `down` (exited with an error), `stopped` or `inactive`.
- `checks[].status` is `up` or `down`, where `down` means "not up"; `checks[].monitorStatus` tells a real failure (`down`) from `pending`, `paused`, `silenced`, `maintenance` and `unknown`.
- `stacks[].self` marks Moorage's own stack and `stacks[].readOnly` a stack on a read-only host.

## Supported Integrations

- **Homepage (`customapi` widget):** Copy the generated `services.yaml` snippet from the Widget Builder.
- **Home Assistant Lovelace Card:** Uses the MQTT discovery entities published by the **Home Assistant (MQTT discovery)** add-on (`docs/home-assistant.md`).
- **Custom Dashboards:** Fetch `GET /api/integrations/summary` with the Bearer token.

## Public SVG Status Badges

Every **published** status page exposes a crisp inline SVG status badge without authentication tokens:

- Slug route: `/status/<slug>/badge.svg`
- Custom domain route: `/badge.svg`

Unpublished pages always return `404` and strict `Content-Security-Policy` headers (`frame-ancestors 'none'`) remain intact.
