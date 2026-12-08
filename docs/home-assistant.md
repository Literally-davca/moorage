# Home Assistant (MQTT Discovery)

Moorage includes a built-in **Home Assistant (MQTT discovery)** publisher (`home-assistant-mqtt`). It runs on the hub — remote Moorage agents require no updates.

## Setup

1. Ensure an MQTT broker (such as Eclipse Mosquitto) is reachable from Moorage and integrated into Home Assistant (`Settings → Devices & services → MQTT`).
2. In Moorage, open **Settings → Add-ons**, enable **Home Assistant (MQTT discovery)**, and click **Configure**.
3. Enter:
   - **MQTT broker URL** (`tcp://...`, `tls://...`, `ssl://...`, `ws://...`, or `wss://...`)
   - **Username** and **Password** (optional; password is stored securely and never shown again or logged)
   - **Discovery prefix** (defaults to `homeassistant`)
4. Click **Test** to verify broker reachability, then **Save**.

## Entities & Devices

Moorage publishes MQTT discovery payloads (`retain: true`) under `<prefix>/<component>/moorage/<object_id>/config` and updates states on change and every 60 seconds:

- **Per Host device** (`moorage_host_<host>`):
  - `binary_sensor.moorage_<host>_online` (`connectivity`)
  - `sensor.moorage_<host>_cpu` (`%`, sum of running stack CPU)
  - `sensor.moorage_<host>_ram` (`%`)
  - `sensor.moorage_<host>_disk` (`%`)
  - `sensor.moorage_<host>_stacks_running`
  - `sensor.moorage_<host>_updates`
- **Per Stack device** (`moorage_stack_<host>_<stack>`, linked to its host via `via_device`):
  - `sensor.moorage_<host>_<stack>_status` (`running`, `partial`, or `stopped`)
  - `binary_sensor.moorage_<host>_<stack>_update` (`update`)
  - `sensor.moorage_<host>_<stack>_cpu` (`%`)
  - `sensor.moorage_<host>_<stack>_ram` (`MB`)
- **Monitor checks**:
  - `binary_sensor.moorage_check_<id>` (`ON` = up, `OFF` = down)

### Availability & Deletion Cleanup

- Moorage configures MQTT Last Will & Testament on `<prefix>/moorage/status` (`offline` on disconnect, `online` while connected).
- When a stack, host or check is deleted in Moorage, empty retained discovery payloads (`""`, `retain: true`) are published automatically so stale entities disappear from Home Assistant.

## Command buttons (optional)

Off by default: without them every entity is read-only, so broker credentials never become control over your hosts. In **Settings > Add-ons > Home Assistant**, tick *Allow Home Assistant to control the stacks ticked below* and the stacks.

- Default actions are **Restart** and **Update images**. **Start** and **Stop** are opt-in, either as two buttons or as one **Power** switch that mirrors whether the stack runs. Start does what Start in the web UI does (`compose up`), so it also applies saved but not yet deployed changes. There is no delete and no compose editing. Moorage's own stack and read-only hosts never get buttons.
- *Different rules for single stacks* overrides the defaults per stack and action: off, allowed, or needs approval.
- With approval, a press waits up to 15 minutes in the same settings panel (and is announced through your notification channels); repeated presses don't pile up.
- A press publishes `PRESS` on `<prefix>/moorage/cmd/<secret>/<host>_<stack>/<action>` (the switch publishes `ON` or `OFF` on `.../power`). Retained messages are ignored, a stack accepts one press per 10 seconds, and a busy stack refuses. The outcome is published on `<prefix>/moorage/stack/<host>_<stack>/last_command` (`"status":"pending_approval"` while it waits).
- Every press is written to the audit log (`mqtt.stack_restart`, `mqtt.stack_update`, `mqtt.stack_start`, `mqtt.stack_stop`, `mqtt.command_queued`, `mqtt.command_expired`).
- **The secret in the topic is not a password.** The discovery message that Home Assistant reads contains it, so anyone who can read your broker's topics sees it. It only stops someone who can publish but not read from guessing the topic. Give Moorage's broker user its own ACL (it needs write access to `<prefix>/moorage/#` and read access to `<prefix>/moorage/cmd/#`), and keep other clients away from the command topics.
- *Make a new secret when saving* publishes the buttons again under new topics; old Home Assistant automations that use the old topics stop working.
