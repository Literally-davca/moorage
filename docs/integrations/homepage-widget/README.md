# Homepage widget (prepared, not submitted)

Files for a pull request to [gethomepage/homepage](https://github.com/gethomepage/homepage). Nothing here runs in Moorage.
**Not tested inside Homepage**: run their dev server and tests before opening the PR.

## Changes in their repository

1. `src/widgets/moorage/widget.js` and `component.jsx`: the two files next to this one.
2. `src/widgets/components.js`: `moorage: dynamic(() => import("./moorage/component")),`
3. `src/widgets/widgets.js`: `import moorage from "./moorage/widget";` and `moorage,` in the list.
4. `src/utils/proxy/handlers/credentialed.js`: add `"moorage"` to the list of types that send `Authorization: Bearer <key>`.
5. `public/locales/en/common.json`:

   ```json
   "moorage": { "running": "Stacks up", "hosts": "Hosts", "down": "Checks down", "updates": "Updates" }
   ```

6. `docs/widgets/services/moorage.md` (add it to `mkdocs.yml`):

   ```markdown
   ---
   title: Moorage
   description: Moorage Widget Configuration
   ---

   Learn more about [Moorage](https://github.com/literally-davca/moorage).

   Create a widget token in Moorage under **Settings → Integrations**.

   Allowed fields: `["running", "hosts", "down", "updates"]`.

   ~~~yaml
   widget:
     type: moorage
     url: http://moorage.host.or.ip:port
     key: mwg_your_widget_token
   ~~~
   ```

## Pull request text

> **Add Moorage service widget**
>
> Moorage is an MIT-licensed, self-hosted manager of Docker Compose stacks across hosts. The widget shows running stacks, online hosts, failing checks and available image updates.
> It calls one read-only endpoint (`GET /api/integrations/summary`) with a widget token that can read nothing else, and passes only the counters to the browser.

Check their contribution rules first: they ask for a minimum of project popularity for new widgets and may close the request on that ground.
