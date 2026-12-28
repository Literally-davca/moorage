import type { IconName } from './Icon.svelte';
import type { AddonInfo } from './api';

export type ConfigurableAddonId =
  | 'assistant'
  | 'home-assistant-mqtt'
  | 'mcp-server'
  | 'stack-scheduler'
  | 'registry-webhooks'
  | 'socket-proxy-check'
  | 'status-snapshot'
  | 'prometheus-grafana'
  | 'restic-backup';

export interface AddonSettingsMeta {
  id: ConfigurableAddonId;
  label: string;
  shortLabel: string;
  icon: IconName;
  summary: string;
  perHost?: boolean;
}

export const CONFIGURABLE_ADDONS: AddonSettingsMeta[] = [
  {
    id: 'assistant',
    label: 'AI Assistant',
    shortLabel: 'AI Assistant',
    icon: 'wand',
    summary: 'Configure LLM providers, models, and approval levels for the assistant.',
  },
  {
    id: 'home-assistant-mqtt',
    label: 'Home Assistant (MQTT)',
    shortLabel: 'Home Assistant',
    icon: 'home',
    summary: 'MQTT broker connection, discovery prefix, command buttons, and approval queue.',
  },
  {
    id: 'mcp-server',
    label: 'MCP AI Server',
    shortLabel: 'MCP Server',
    icon: 'robot',
    summary: 'Streamable HTTP MCP endpoint, scoped client tokens, and pending deploy drafts.',
  },
  {
    id: 'stack-scheduler',
    label: 'Stack Scheduler',
    shortLabel: 'Scheduler',
    icon: 'calendar',
    summary: 'Cron-based restart, start, stop, pull+up, and container exec tasks.',
  },
  {
    id: 'registry-webhooks',
    label: 'Registry Webhooks',
    shortLabel: 'Registry Webhooks',
    icon: 'webhook',
    summary: 'Inbound registry webhook receivers with optional HMAC verification.',
  },
  {
    id: 'socket-proxy-check',
    label: 'Socket Proxy Auditor',
    shortLabel: 'Socket Proxy',
    icon: 'shield',
    summary: 'Scan hosts for exposed Docker sockets and generate scoped proxy snippets.',
  },
  {
    id: 'status-snapshot',
    label: 'Static Status Snapshot',
    shortLabel: 'Status Snapshot',
    icon: 'world',
    summary: 'Publish static offline-resilient status pages to S3, WebDAV, or GitHub Pages.',
  },
  {
    id: 'prometheus-grafana',
    label: 'Prometheus & Grafana',
    shortLabel: 'Prometheus & Grafana',
    icon: 'pulse',
    summary: 'Generate scrape configs, alert rules, Grafana dashboards, and homelab widgets.',
  },
  {
    id: 'restic-backup',
    label: 'Restic Backup',
    shortLabel: 'Restic Backup',
    icon: 'download',
    summary: 'Per-host Restic sidecar backup options, including stack snapshot backups.',
    perHost: true,
  },
];

const configurableMap = new Map<string, AddonSettingsMeta>(CONFIGURABLE_ADDONS.map((m) => [m.id, m]));

export function addonSettingsMeta(id: string): AddonSettingsMeta | undefined {
  return configurableMap.get(id);
}

export function isConfigurableAddon(id: string): id is ConfigurableAddonId {
  return configurableMap.has(id);
}

export function addonSettingsHref(id: ConfigurableAddonId): string {
  return `#/settings/addon/${encodeURIComponent(id)}`;
}

export function isAddonConfigurableNow(addon: AddonInfo): boolean {
  return isConfigurableAddon(addon.id) && addon.enabled;
}

export const ADDON_GUIDES: Record<string, { title: string; steps: string[]; envNote?: string }> = {
  'coolify-integration': {
    title: 'Coolify Integration Guide',
    steps: [
      'Enable the Coolify integration add-on in Settings → Extensions → Add-ons.',
      'Open Settings → Network & integrations → Connections → Coolify API.',
      'In Coolify open Keys & Tokens → API tokens and create a token with read + deploy scopes.',
      'Paste your Coolify URL and token (enable Allow private/Tailscale IPs if needed) and click Test connection.',
      'Moorage decodes Coolify stack UUIDs into real project/app names globally and adds Start, Stop, Restart, Redeploy, deployments & .env editing inside stack details.',
    ],
    envNote: 'Optional env overrides: MOORAGE_COOLIFY_URL, MOORAGE_COOLIFY_TOKEN, MOORAGE_COOLIFY_ALLOW_PRIVATE=1',
  },
  'proxy-labels': {
    title: 'Reverse Proxy Labels Guide',
    steps: [
      'Enable Reverse proxy labels in Settings → Extensions → Add-ons.',
      'Add Traefik (Host(...)), Caddy, or moorage.url labels to your compose services.',
      'Open links appear automatically on stack headers and Ctrl+K Command Palette.',
    ],
  },
  'official-templates': {
    title: 'Official Templates Guide',
    steps: [
      'Enable Official Moorage templates in Settings → Extensions → Add-ons.',
      'Open Templates in the top navigation bar to deploy curated stacks with auto-generated secrets and variables.',
      'Add additional custom template repositories in Settings → Extensions → Template sources.',
    ],
  },
  'prometheus-grafana': {
    title: 'Prometheus & Grafana Guide',
    steps: [
      'Enable Prometheus / Grafana metrics in Settings → Extensions → Add-ons.',
      'Open Settings → Extensions → Prometheus & Grafana to copy VictoriaMetrics/Prometheus scrape configs or JSON dashboards.',
      'Optionally pair Grafana URL + Service Account Token in Settings → Network & integrations → Connections to push dashboards in 1 click.',
    ],
    envNote: 'Set MOORAGE_METRICS_TOKEN in env to lock metrics endpoints.',
  },
  'stack-scheduler': {
    title: 'Stack Scheduler Guide',
    steps: [
      'Enable Stack Scheduler in Settings → Extensions → Add-ons, then open Settings → Extensions → Scheduler.',
      'Create cron tasks (e.g. 0 4 * * *) to run restart, start, stop, pull+up, or container exec jobs on any stack.',
    ],
  },
  'socket-proxy-check': {
    title: 'Socket Proxy Security Guide',
    steps: [
      'Enable Socket Proxy Auditor in Settings → Extensions → Add-ons, then open Settings → Extensions → Socket Proxy.',
      'Run Scan hosts to inspect any stack mounting /var/run/docker.sock directly and replace it with a scoped docker-socket-proxy snippet.',
    ],
  },
  'registry-webhooks': {
    title: 'Registry Webhooks Guide',
    steps: [
      'Enable Registry Webhooks in Settings → Extensions → Add-ons, then open Settings → Extensions → Registry Webhooks.',
      'Generate a webhook receiver URL & HMAC secret and add it to GHCR, Docker Hub, or Gitea webhooks to check or apply image updates automatically on push.',
    ],
  },
  assistant: {
    title: 'AI Assistant Guide',
    steps: [
      'Enable the add-on and open Settings → Extensions → AI Assistant to configure an Anthropic, OpenAI, Gemini, or local Ollama / OpenAI-compatible provider.',
      'Choose per kind of change whether the assistant only advises, proposes a change you apply, or does it on its own.',
      'Open the panel with Ctrl+J or the wand icon in the top bar. The chat lives only in your browser tab.',
    ],
  },
  'status-snapshot': {
    title: 'Static Status Page Snapshot Guide',
    steps: [
      'Create the bucket, WebDAV folder or GitHub Pages repository yourself – Moorage only writes files into it.',
      'Enable the add-on, open Settings → Extensions → Status Snapshot, fill in the target and use Test write access.',
      'Point a domain (or the bucket website URL) at the snapshot; it stays online when this server is down and says so when it gets out of date.',
    ],
  },
  'mcp-server': {
    title: 'MCP AI Server Guide',
    steps: [
      'Enable MCP Server and open Settings → Extensions → MCP Server to generate an ACL-scoped bearer token.',
      'Point Claude Desktop, Cursor, or another MCP client at the Streamable HTTP endpoint.',
      'Keep "Require human approval" on so create/update/deploy drafts wait for your approval here. Note: start/stop/restart/pull and rollback are not held by approval — the scope you pick is what limits them.',
    ],
  },
  'home-assistant-mqtt': {
    title: 'Home Assistant (MQTT discovery) Guide',
    steps: [
      'Enable the add-on and open Settings → Extensions → Home Assistant.',
      'Enter your MQTT broker URL (for example tcp://mosquitto:1883), optional username/password, and discovery prefix (default homeassistant).',
      'Click Test to check connectivity, then Save. Home Assistant auto-discovers hosts, stacks (via_device) and checks without restarting HA.',
    ],
  },
  'restic-backup': {
    title: 'Restic Backup Guide',
    steps: [
      'Install the Restic Backup sidecar on one or more hosts in Settings → Extensions → Add-ons.',
      'Open Settings → Extensions → Restic Backup to choose whether stack snapshots are included in each host backup.',
    ],
  },
};
