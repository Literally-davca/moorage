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

## Read-only V1

Entities are read-only in V1 (no MQTT command buttons to restart/update stacks) so broker credentials never become remote code execution across Moorage hosts.
