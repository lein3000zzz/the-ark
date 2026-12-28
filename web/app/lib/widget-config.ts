import type { ConnectorBody, WidgetBody } from '~/api/client'

import type { WidgetKind } from './widgets'

/** How much a widget shows. It decides what each of the settings below is unless it is changed. */
export type Density = 'compact' | 'standard' | 'detailed'

export const DENSITIES: { id: Density; label: string }[] = [
  { id: 'compact', label: 'Compact' },
  { id: 'standard', label: 'Standard' },
  { id: 'detailed', label: 'Detailed' },
]

type Amount = 5 | 10 | 20

/** What can be chosen for each kind of widget, under the names that its config has. */
export interface DisplaySettings {
  system_health: { show_version: boolean; show_db_latency: boolean; show_updates: boolean }
  bookmarks: {
    layout: 'cards' | 'status'
    show_uptime: boolean
    show_tls: boolean
    show_latency: boolean
    show_sparklines: boolean
    show_descriptions: boolean
  }
  connector_summary: Record<never, never>
  proxmox_overview: {
    show_meters: boolean
    show_stats: boolean
    show_nodes: boolean
    show_guests: boolean
    guest_filter: 'running' | 'all'
    max_items: Amount
    show_storage: boolean
  }
  tailscale_overview: {
    show_meter: boolean
    show_stats: boolean
    show_devices: boolean
    device_filter: 'online' | 'issues' | 'all'
    max_items: Amount
  }
  grafana_alerts: {
    show_stats: boolean
    show_firing_list: boolean
    max_items: 5 | 10
    show_metrics: boolean
    show_dashboards: boolean
  }
  cliproxy_overview: {
    quota_mode: 'lowest' | 'all'
    show_balances: boolean
    show_stats: boolean
    show_accounts: boolean
    max_items: Amount
    show_models: boolean
  }
}

export interface Display<Kind extends WidgetKind = WidgetKind> {
  density: Density
  settings: DisplaySettings[Kind]
}

type Value = boolean | string | number
type Config = WidgetBody['config']

const PRESETS: { [Kind in WidgetKind]: Record<Density, DisplaySettings[Kind]> } = {
  system_health: {
    compact: { show_version: false, show_db_latency: false, show_updates: false },
    standard: { show_version: true, show_db_latency: true, show_updates: false },
    detailed: { show_version: true, show_db_latency: true, show_updates: true },
  },
  bookmarks: {
    compact: {
      layout: 'cards',
      show_uptime: false,
      show_tls: false,
      show_latency: false,
      show_sparklines: false,
      show_descriptions: false,
    },
    standard: {
      layout: 'cards',
      show_uptime: false,
      show_tls: false,
      show_latency: true,
      show_sparklines: true,
      show_descriptions: true,
    },
    detailed: {
      layout: 'cards',
      show_uptime: true,
      show_tls: true,
      show_latency: true,
      show_sparklines: true,
      show_descriptions: true,
    },
  },
  connector_summary: { compact: {}, standard: {}, detailed: {} },
  proxmox_overview: {
    compact: {
      show_meters: false,
      show_stats: true,
      show_nodes: false,
      show_guests: false,
      guest_filter: 'running',
      max_items: 5,
      show_storage: false,
    },
    standard: {
      show_meters: true,
      show_stats: true,
      show_nodes: false,
      show_guests: false,
      guest_filter: 'running',
      max_items: 5,
      show_storage: false,
    },
    detailed: {
      show_meters: true,
      show_stats: true,
      show_nodes: true,
      show_guests: true,
      guest_filter: 'running',
      max_items: 10,
      show_storage: true,
    },
  },
  tailscale_overview: {
    compact: {
      show_meter: false,
      show_stats: true,
      show_devices: false,
      device_filter: 'online',
      max_items: 5,
    },
    standard: {
      show_meter: true,
      show_stats: true,
      show_devices: false,
      device_filter: 'online',
      max_items: 5,
    },
    detailed: {
      show_meter: true,
      show_stats: true,
      show_devices: true,
      device_filter: 'online',
      max_items: 10,
    },
  },
  grafana_alerts: {
    compact: {
      show_stats: true,
      show_firing_list: false,
      max_items: 5,
      show_metrics: false,
      show_dashboards: false,
    },
    standard: {
      show_stats: true,
      show_firing_list: false,
      max_items: 5,
      show_metrics: false,
      show_dashboards: false,
    },
    detailed: {
      show_stats: true,
      show_firing_list: true,
      max_items: 10,
      show_metrics: true,
      show_dashboards: true,
    },
  },
  cliproxy_overview: {
    compact: {
      quota_mode: 'lowest',
      show_balances: false,
      show_stats: false,
      show_accounts: false,
      max_items: 5,
      show_models: false,
    },
    standard: {
      quota_mode: 'lowest',
      show_balances: false,
      show_stats: true,
      show_accounts: false,
      max_items: 5,
      show_models: false,
    },
    detailed: {
      quota_mode: 'all',
      show_balances: true,
      show_stats: true,
      show_accounts: true,
      max_items: 10,
      show_models: true,
    },
  },
}

/** The status board is there for what the cards leave out at first. */
const BOARD: Record<Density, DisplaySettings['bookmarks']> = {
  compact: {
    layout: 'status',
    show_uptime: true,
    show_tls: true,
    show_latency: false,
    show_sparklines: false,
    show_descriptions: false,
  },
  standard: {
    layout: 'status',
    show_uptime: true,
    show_tls: true,
    show_latency: true,
    show_sparklines: true,
    show_descriptions: false,
  },
  detailed: {
    layout: 'status',
    show_uptime: true,
    show_tls: true,
    show_latency: true,
    show_sparklines: true,
    show_descriptions: true,
  },
}

interface Switch {
  label: string
  hint?: string
}

interface Choices<Option extends Value = Value> {
  label: string
  options: readonly { value: Option; label: string }[]
  /** The switch without which it changes nothing. */
  needs?: string
}

type Control<Setting> = [Setting] extends [boolean] ? Switch : Choices<Setting & Value>

const amounts = <Option extends number>(label: string, needs: string, options: Option[]) => ({
  label,
  needs,
  options: options.map((value) => ({ value, label: String(value) })),
})

/** What the dialog offers, in this order. What is not among it is not read from a config. */
const CONTROLS: {
  [Kind in WidgetKind]: {
    [Name in keyof DisplaySettings[Kind]]-?: Control<DisplaySettings[Kind][Name]>
  }
} = {
  system_health: {
    show_version: { label: 'Version' },
    show_db_latency: { label: 'Database latency' },
    show_updates: { label: 'New release', hint: 'Says so when there is a newer version.' },
  },
  bookmarks: {
    layout: {
      label: 'Layout',
      options: [
        { value: 'cards', label: 'Cards' },
        { value: 'status', label: 'Status board' },
      ],
    },
    show_uptime: { label: 'Uptime of the last 24 hours' },
    show_tls: { label: 'Days left on the TLS certificate' },
    show_latency: { label: 'Latency' },
    show_sparklines: { label: 'Charts of the last checks' },
    show_descriptions: { label: 'Descriptions' },
  },
  connector_summary: {},
  proxmox_overview: {
    show_meters: { label: 'Usage of the cluster' },
    show_stats: { label: 'Numbers of nodes and guests' },
    show_nodes: { label: 'Nodes' },
    show_storage: { label: 'Storage pools' },
    show_guests: { label: 'Virtual machines and containers' },
    guest_filter: {
      label: 'Which guests',
      needs: 'show_guests',
      options: [
        { value: 'running', label: 'Running' },
        { value: 'all', label: 'All' },
      ],
    },
    max_items: amounts('How many guests', 'show_guests', [5, 10, 20]),
  },
  tailscale_overview: {
    show_meter: { label: 'Part of the devices online' },
    show_stats: { label: 'Numbers of devices, exit nodes and updates' },
    show_devices: { label: 'Devices' },
    device_filter: {
      label: 'Which devices',
      needs: 'show_devices',
      options: [
        { value: 'online', label: 'Online' },
        { value: 'issues', label: 'With issues' },
        { value: 'all', label: 'All' },
      ],
    },
    max_items: amounts('How many devices', 'show_devices', [5, 10, 20]),
  },
  grafana_alerts: {
    show_stats: { label: 'Numbers of alerts and dashboards' },
    show_metrics: { label: 'Metrics', hint: 'The queries of the connector, with their last hour.' },
    show_dashboards: { label: 'Links to dashboards' },
    show_firing_list: { label: 'Alerts that fire or are about to' },
    max_items: amounts('How many alerts', 'show_firing_list', [5, 10]),
  },
  cliproxy_overview: {
    quota_mode: {
      label: 'Quotas',
      options: [
        { value: 'lowest', label: 'Lowest of each provider' },
        { value: 'all', label: 'All of them' },
      ],
    },
    show_balances: { label: 'Balances and credits' },
    show_stats: { label: 'Numbers of requests and accounts' },
    show_models: { label: 'Models' },
    show_accounts: { label: 'Accounts' },
    max_items: amounts('How many accounts', 'show_accounts', [5, 10, 20]),
  },
}

const DENSITY_KEY = 'density'
const LAYOUT_KEY = 'layout'
/** The API goes by the same name when it reads a backup. */
const CONNECTOR_KEY = 'connector_id'

type AnyControl = Switch | Choices
type AnySettings = Record<string, Value>

const controlsOf = (kind: WidgetKind): [string, AnyControl][] => Object.entries(CONTROLS[kind])

const accepts = (control: AnyControl, value: unknown): value is Value =>
  'options' in control
    ? control.options.some((option) => option.value === value)
    : typeof value === 'boolean'

function presetOf(kind: WidgetKind, density: Density, layout: unknown): AnySettings {
  const presets = kind === 'bookmarks' && layout === 'status' ? BOARD : PRESETS[kind]

  return { ...presets[density] }
}

/** What of some values is no other than what comes with a density. */
function changesOf(kind: WidgetKind, density: Density, values: Record<string, unknown>) {
  const preset = presetOf(kind, density, values[LAYOUT_KEY])

  return Object.fromEntries(
    controlsOf(kind).flatMap(([name, control]) => {
      const value = values[name]

      return accepts(control, value) && value !== preset[name] ? [[name, value] as const] : []
    }),
  )
}

/**
 * How a widget is to look. A config says only what differs from the density, so an empty one is
 * the standard. What is odd in it is as if it were not there: it may come from a file.
 */
export function displayOf<Kind extends WidgetKind>(kind: Kind, config: Config = {}): Display<Kind> {
  const density = DENSITIES.find(({ id }) => id === config[DENSITY_KEY])?.id ?? 'standard'

  return {
    density,
    settings: {
      ...presetOf(kind, density, config[LAYOUT_KEY]),
      ...changesOf(kind, density, config),
    } as unknown as DisplaySettings[Kind],
  }
}

const valuesOf = (display: Display): AnySettings => ({ ...display.settings }) as AnySettings

/** Goes back to what comes with a density. Which layout it is has nothing to do with that. */
export const withDensity = (kind: WidgetKind, display: Display, density: Density): Display => ({
  density,
  settings: presetOf(
    kind,
    density,
    valuesOf(display)[LAYOUT_KEY],
  ) as unknown as Display['settings'],
})

/** Changes one setting. Another layout brings its own, apart from what was changed by hand. */
export function withSetting(
  kind: WidgetKind,
  display: Display,
  name: string,
  value: Value,
): Display {
  const { density } = display
  const values = valuesOf(display)
  const settings =
    name === LAYOUT_KEY
      ? { ...presetOf(kind, density, value), ...changesOf(kind, density, values), [name]: value }
      : { ...values, [name]: value }

  return { density, settings: settings as unknown as Display['settings'] }
}

/** The config to store. What it had that is not about the look stays as it is. */
export function configOf(kind: WidgetKind, config: Config, display: Display): Config {
  const known = new Set([DENSITY_KEY, ...controlsOf(kind).map(([name]) => name)])
  const others = Object.fromEntries(Object.entries(config).filter(([name]) => !known.has(name)))
  const values = valuesOf(display)

  return {
    ...others,
    ...(display.density !== 'standard' && { [DENSITY_KEY]: display.density }),
    // The other settings are read by it, so it cannot be told from them.
    ...(values[LAYOUT_KEY] === 'status' && { [LAYOUT_KEY]: 'status' }),
    ...changesOf(kind, display.density, values),
  }
}

export type DisplayControl = {
  name: string
  label: string
  value: Value
} & ({ type: 'switch'; hint?: string } | { type: 'choice'; options: Choices['options'] })

/** What there is to set as things are. A choice about something that is off is left out. */
export function displayControls(kind: WidgetKind, display: Display): DisplayControl[] {
  const values = valuesOf(display)

  return controlsOf(kind).flatMap(([name, control]): DisplayControl[] => {
    const { label } = control
    const value = values[name] ?? false

    if (!('options' in control)) {
      return [{ type: 'switch', name, label, value, hint: control.hint }]
    }

    return control.needs === undefined || values[control.needs] === true
      ? [{ type: 'choice', name, label, value, options: control.options }]
      : []
  })
}

/** The kind of connector that a widget is about, or nothing. */
export const CONNECTOR_KINDS: Partial<Record<WidgetKind, ConnectorBody['kind']>> = {
  proxmox_overview: 'proxmox',
  tailscale_overview: 'tailscale',
  grafana_alerts: 'grafana',
  cliproxy_overview: 'cliproxy',
}

/** The ID of the only connector that a widget is about, or nothing for all of its kind. */
export function pinOf(config: Config | undefined): string | undefined {
  const id = config?.[CONNECTOR_KEY]

  return typeof id === 'string' && id !== '' ? id : undefined
}

export function withPin(config: Config, id: string): Config {
  const { [CONNECTOR_KEY]: _, ...others } = config

  return id ? { ...others, [CONNECTOR_KEY]: id } : others
}

const pick = (parts: Record<string, boolean>): string[] =>
  Object.keys(parts).filter((name) => parts[name] === true)

/** The lists of a snapshot that a widget shows something of, apart from the summary. */
function partsOf({ kind, config }: WidgetBody): string[] {
  switch (kind) {
    case 'proxmox_overview': {
      const { settings } = displayOf(kind, config)

      return pick({
        nodes: settings.show_nodes,
        guests: settings.show_guests,
        storage: settings.show_storage,
      })
    }
    case 'tailscale_overview':
      return pick({ devices: displayOf(kind, config).settings.show_devices })
    case 'grafana_alerts': {
      const { settings } = displayOf(kind, config)

      return pick({
        alerts: settings.show_firing_list,
        queries: settings.show_metrics,
        dashboards: settings.show_dashboards,
      })
    }
    case 'cliproxy_overview': {
      const { density, settings } = displayOf(kind, config)

      return pick({
        in_flight: settings.show_stats && density === 'detailed',
        quotas: settings.quota_mode === 'all',
        accounts: settings.show_accounts || settings.show_balances,
        models: settings.show_models,
      })
    }
    default:
      return []
  }
}

/** The parts of a connector's snapshots that some widget needs. The lists may be long. */
export function neededParts(
  widgets: WidgetBody[] | null,
  { id, kind }: Pick<ConnectorBody, 'id' | 'kind'>,
): string[] {
  const about = (widgets ?? []).filter(
    (widget) => CONNECTOR_KINDS[widget.kind] === kind && (pinOf(widget.config) ?? id) === id,
  )

  return [...new Set(['summary', ...about.flatMap(partsOf)])]
}
