# Standby hub

A second Moorage that keeps a copy of the hub and takes over when **you** promote it. No automatic
failover, one standby.

## Set up

1. On the hub: **Settings → Backups → Standby hub → Pair a standby**.
2. Start Moorage on another machine with an empty data folder and:

   ```sh
   MOORAGE_STANDBY_OF=hub.lan:5081     # the hub's agent port
   MOORAGE_JOIN_TOKEN=mj1.…            # the code, first start only
   ```

3. Give every agent both addresses: `MOORAGE_HUB=hub.lan:5081,standby.lan:5081`. The screens list the
   agents that don't have them.

Copies run every minute over mutual TLS: the database, the agent CA and the stacks of the hub's own
host. A broken-off copy never replaces the last good one. The standby runs no checks, alerts, GitOps,
updates or schedules, and it is not updated automatically: update it when the hub moved to a newer
database version (it says so). **It holds every secret of the hub.**

## Take over

1. Make sure the old hub is really down.
2. Open the standby's web page, enter the promote code (in its log, and in
   `<data>/standby/promote-code`) and confirm. It restarts as the hub; sign in with your usual account.
3. Remove `MOORAGE_STANDBY_OF` and `MOORAGE_JOIN_TOKEN` when convenient (they are ignored now).
4. Stacks of the old hub's own host are on disk but **not started**: deploy the ones you want.
5. Move what points at the old address: DNS, reverse proxy, push URLs, webhooks, MCP clients.

## Two hubs at once

Promotion raises the hub epoch, signed with the shared CA. Agents remember it and refuse an older
hub; the new hub keeps telling the old one to stop, and an old hub that hears it only shows "This hub
was replaced". While the two can't reach each other, both may run checks and send alerts.

To reuse the old machine, start it as the new standby (`MOORAGE_STANDBY_OF` pointing at the new hub).
