import type {
  AlertChannelBody,
  AlertIncidentBody,
  AlertRuleBody,
  AlertSettingsBody,
  AlertSignalBody,
  PluginManifest,
  StarterRuleBody,
} from '~/api/client'

import type { AlertsData, AlertSource } from './alerts'
import { fieldOf, pluginOf } from './plugins.fixture'

export const NOW = Date.parse('2026-01-02T12:00:00Z')

export const signalOf = (more: Partial<AlertSignalBody> = {}): AlertSignalBody => ({
  key: 'node.mem_pct',
  label: 'Memory of the node',
  entity: '',
  entity_label: '',
  unit: '%',
  kind: 'numeric',
  value: 42,
  ...more,
})

export const sourceOf = (more: Partial<AlertSource> = {}): AlertSource => ({
  source_kind: 'connector',
  source_id: 'c1',
  source_name: 'Home',
  connector_kind: 'proxmox',
  status: 'ok',
  signals: [],
  watched: true,
  ...more,
})

/** A cluster of two nodes, a proxy and a blog. */
export const sources = (): AlertSource[] => [
  sourceOf({
    signals: [
      signalOf({ key: 'up', label: 'Connector is up', unit: '', kind: 'state', value: 1 }),
      signalOf({ key: 'latency_ms', label: 'Response time', unit: 'ms', value: 120 }),
      signalOf({ entity: 'pve-1', entity_label: 'pve-1', value: 40 }),
      signalOf({ entity: 'pve-2', entity_label: 'pve-2', value: 71.5 }),
      signalOf({
        key: 'node.online',
        label: 'Node is online',
        entity: 'pve-1',
        entity_label: 'pve-1',
        unit: '',
        kind: 'state',
        value: 1,
      }),
    ],
  }),
  sourceOf({
    source_id: 'c2',
    source_name: 'Proxy',
    connector_kind: 'cliproxy',
    signals: [
      signalOf({
        key: 'quota.remaining_pct',
        label: 'Quota left',
        entity: 'provider/acme',
        entity_label: 'acme',
        value: 64,
      }),
    ],
  }),
  sourceOf({
    source_kind: 'bookmark',
    source_id: 'b1',
    source_name: 'Blog',
    connector_kind: '',
    signals: [
      signalOf({ key: 'up', label: 'Service is up', unit: '', kind: 'state', value: 1 }),
      signalOf({
        key: 'tls_expires_at',
        label: 'Certificate expires',
        unit: 'days',
        kind: 'expiry',
        value: 30,
      }),
    ],
  }),
]

export const plugins = (): PluginManifest[] => [
  pluginOf({ id: 'proxmox', name: 'Proxmox' }),
  pluginOf({ id: 'cliproxy', name: 'CLIProxy' }),
]

export const names = () => ({ sources: sources(), plugins: plugins() })

export const ARK_EVENTS = ['auth.new_signin', 'update.available']

export const ruleOf = (more: Partial<AlertRuleBody> = {}): AlertRuleBody => ({
  id: 'r1',
  name: 'Memory is short',
  enabled: true,
  severity: 'warning',
  rule_type: 'threshold',
  target_scope: 'all_kind',
  source_kind: 'connector',
  connector_kind: 'proxmox',
  source_id: null,
  signal_key: 'node.mem_pct',
  entity_pattern: '',
  config: { op: 'gt', fire_value: 90, clear_value: 85 },
  channel_ids: [],
  starter_key: '',
  muted_until: null,
  mute_until_recovered: false,
  firing: 0,
  pending: 0,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  ...more,
})

export const incidentOf = (more: Partial<AlertIncidentBody> = {}): AlertIncidentBody => ({
  id: 'i1',
  rule_id: 'r1',
  rule_name: 'Memory is short',
  severity: 'critical',
  source_kind: 'connector',
  source_id: 'c1',
  source_name: 'Home',
  entity: 'pve-2',
  entity_label: 'pve-2',
  status: 'firing',
  summary: 'pve-2: Memory of the node at 93 %',
  detail: 'It swaps',
  started_at: '2026-01-02T11:15:00Z',
  resolved_at: null,
  muted_until: null,
  mute_until_recovered: false,
  ...more,
})

export const channelOf = (more: Partial<AlertChannelBody> = {}): AlertChannelBody => ({
  id: 'ch1',
  kind: 'telegram',
  name: 'My phone',
  enabled: true,
  config: { mode: 'polling', chat_id: '1' },
  secret_fields: ['bot_token'],
  linkable: true,
  linked_to: '@ada',
  last_error: '',
  last_sent_at: '2026-01-02T10:00:00Z',
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  ...more,
})

const kindOf = (more: Partial<PluginManifest>): PluginManifest =>
  pluginOf({ category: 'alert_channel', source: 'builtin', ...more })

export const channelKinds = (): PluginManifest[] => [
  kindOf({
    id: 'email',
    name: 'Email',
    config_schema: [
      fieldOf({ key: 'to', label: 'To', help: 'Left empty, it is the address of the admin.' }),
      fieldOf({ key: 'subject_prefix', label: 'Start of the subject', default: '[The Ark]' }),
    ],
  }),
  kindOf({
    id: 'telegram',
    name: 'Telegram',
    config_schema: [
      fieldOf({
        key: 'mode',
        label: 'Get answers by',
        type: 'select',
        default: 'polling',
        options: [
          { value: 'polling', label: 'Asking Telegram' },
          { value: 'webhook', label: 'Webhook' },
        ],
      }),
    ],
    secret_schema: [
      fieldOf({
        key: 'bot_token',
        label: 'Bot token',
        type: 'secret',
        required: true,
        secret: true,
      }),
    ],
  }),
  kindOf({
    id: 'webhook',
    name: 'Webhook',
    config_schema: [
      fieldOf({ key: 'timeout_sec', label: 'Timeout (seconds)', type: 'number', default: 10 }),
      fieldOf({ key: 'allow_insecure_tls', label: 'Accept any certificate', type: 'boolean' }),
    ],
    secret_schema: [
      fieldOf({ key: 'url', label: 'Address', type: 'url', required: true, secret: true }),
      fieldOf({ key: 'signing_secret', label: 'Signing secret', type: 'secret', secret: true }),
    ],
  }),
]

export const settingsOf = (more: Partial<AlertSettingsBody> = {}): AlertSettingsBody => ({
  quiet_hours: { enabled: false, start: '23:00', end: '08:00', timezone: 'UTC' },
  quiet_now: false,
  heartbeat_enabled: false,
  heartbeat_interval_sec: 300,
  has_heartbeat_url: false,
  last_ping_at: null,
  last_error: '',
  ...more,
})

export const starterOf = (more: Partial<StarterRuleBody> = {}): StarterRuleBody => ({
  key: 'bookmark_down',
  name: 'Service is down',
  description: 'A bookmarked service does not answer.',
  severity: 'critical',
  source_kind: 'bookmark',
  connector_kind: '',
  enabled: false,
  rule_id: null,
  ...more,
})

export const alertsData = (more: Partial<AlertsData> = {}): AlertsData => ({
  firing: { incidents: [], firing_count: 0 },
  history: { incidents: [], more: false, failed: false },
  rules: [ruleOf()],
  pack: [starterOf()],
  channels: { channels: [channelOf()], kinds: channelKinds() },
  mutes: [],
  settings: settingsOf(),
  signals: {
    sources: sources(),
    ark_events: ARK_EVENTS,
  },
  connectors: [],
  bookmarks: [],
  ...more,
})
