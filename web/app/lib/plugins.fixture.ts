import type { PluginField, PluginList, PluginManifest } from '~/api/client'

export const fieldOf = (more: Partial<PluginField> = {}): PluginField => ({
  key: 'address',
  label: 'Address',
  type: 'string',
  required: false,
  secret: false,
  ...more,
})

/** A plugin that this app has never heard of. */
export const pluginOf = (more: Partial<PluginManifest> = {}): PluginManifest => ({
  id: 'acme',
  name: 'Acme',
  version: '1.0.0',
  description: 'Watches the machines of Acme.',
  category: 'connector',
  source: 'external',
  capabilities: ['poll', 'ui_blocks', 'actions', 'embeds'],
  nav_item: { slug: 'acme', label: 'Acme', icon: 'cpu', order: 25 },
  config_schema: [],
  secret_schema: [],
  widget_specs: [
    {
      kind: 'acme_machines',
      title: 'Acme machines',
      description: 'How many run.',
      default_col_span: 3,
      default_w: 6,
      default_h: 4,
      requires_connector: true,
    },
  ],
  embed_specs: [
    {
      kind: 'acme_status',
      title: 'Acme status',
      description: 'Whether they run.',
      needs_source: true,
      default_badge_label: 'Acme',
      config_fields: [fieldOf({ key: 'show_note', label: 'Show the note', type: 'boolean' })],
    },
  ],
  action_specs: [
    {
      name: 'restart',
      label: 'Restart',
      description: 'Starts all of them again.',
      dangerous: true,
      requires_confirm: true,
      config_gate: 'allow_restart',
    },
  ],
  query_specs: [],
  ...more,
})

const own = (id: string, order: number, widget: string): PluginManifest =>
  pluginOf({
    id,
    name: id,
    source: 'builtin',
    nav_item: { slug: id, label: id, icon: '', order },
    widget_specs: [{ ...pluginOf().widget_specs[0]!, kind: widget }],
    embed_specs: [{ ...pluginOf().embed_specs[0]!, kind: widget }],
  })

/** Two of the plugins that come along, and one that does not. */
export const pluginList = (): PluginList => ({
  plugins: [
    own('tailscale', 20, 'tailscale_overview'),
    own('proxmox', 10, 'proxmox_overview'),
    pluginOf(),
  ],
  widgets: [
    {
      ...pluginOf().widget_specs[0]!,
      kind: 'system_health',
      title: 'x',
      requires_connector: false,
    },
  ],
  embeds: [],
})
