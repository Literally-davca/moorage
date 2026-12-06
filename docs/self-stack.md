# Apply & restart of Moorage's own stack

When Moorage runs from a compose stack, **Apply & restart** on that stack hands `compose up` to a short-lived helper container from the same image. The helper waits for Moorage to come back and puts the previous `compose.yaml` / `.env` back if it doesn't.

## What the helper checks

On Linux Docker the helper runs in the host's network and checks Moorage the way users reach it, for 15 s in a row within 120 s:

- every published TCP port of the Moorage service (on `127.0.0.1`, or on the bound IP);
- with `network_mode: host`, the port Moorage listens on (`MOORAGE_LISTEN`, default 5080). `ports:` combined with `network_mode: host` is refused before saving, because Docker drops those ports;
- every network the old container shared with a reverse proxy (Traefik, Caddy, nginx-proxy, HAProxy…): the new container must be in it and answer on its IP there.

On Docker Desktop, rootless engines, or when host networking is refused, the helper keeps the older check (the container answers or writes a fresh health mark).

## After a rollback

- The restored files are written to the stack history as **Rolled back: <reason>**.
- Every admin sees a banner with the reason, **Show log**, **Open stack** and **Acknowledge**.
- The helper's output is kept in `<data>/self-stack-apply.log` (the last run, at most 256 KiB).

## network_mode: host next to Tailscale Serve

Tailscale Serve makes `tailscaled` listen on the node's tailnet address (for example `100.87.100.2:5080`). A Moorage in the host's network with `MOORAGE_LISTEN=:5080` wants that port on every address, so it stops with `bind: address already in use`, and an Apply & restart rolls back. It can also happen when Moorage ran in a bridge network with `127.0.0.1:5080:5080` (no conflict there) and is switched to `network_mode: host`.

Fix: let Moorage listen on loopback only and reach it through Serve or your reverse proxy:

```sh
# /opt/stacks/moorage/.env
MOORAGE_LISTEN=127.0.0.1:5080
```

then `docker compose up -d` in the stack folder. Moorage helps in three places: the check before Apply & restart reports a port held on another address even when the running Moorage holds the same port, the start error names the variable to set, and Moorage refuses to serve a port through Tailscale that something on the host already uses on all addresses (it offers a free tailnet port instead).

## Manual recovery

If even `compose up` with the previous files fails, Moorage may not come back. On the host, go to the stack folder (for example `/opt/stacks/moorage`) and run:

```sh
docker compose up -d
```

Check `<data>/self-stack-apply.log` and `<data>/self-stack-result.json` for what happened. The previous files of the last attempt are in `<data>/self-stack-prev/` until an apply succeeds. Common causes and fixes are in [Troubleshooting](troubleshooting.md).

## Own builds (fork or own registry)

Moorage updates install only the signed official release. For an image from another registry the image check still sees a newer digest; the self stack then shows **Pull + Apply & restart** instead of the link to Moorage updates. It asks for confirmation (old and new digest), pulls the image, then runs the usual Apply & restart with the saved files, so the helper and its rollback apply. Moorage cannot verify such an image: you trust your registry. Nothing happens automatically, and a host with `MOORAGE_SELF_UPDATE=false` refuses the pull.
