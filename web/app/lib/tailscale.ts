/** What a snapshot of a tailnet has in it. The API's document leaves that to each connector. */
export interface TailscalePayload {
  summary: TailscaleSummary
  devices: TailscaleDevice[]
  expiry_warn_days: number
}

export interface TailscaleSummary {
  devices_total: number
  devices_online: number
  devices_offline: number
  exit_nodes_total: number
  exit_nodes_online: number
  keys_expired: number
  keys_expiring_soon: number
  unauthorized_count: number
  updates_available: number
}

export interface TailscaleDevice {
  id: string
  name: string
  hostname: string
  user: string
  os: string
  client_version: string
  update_available: boolean
  addresses: string[]
  online: boolean
  last_seen: string | null
  tags: string[]
  authorized: boolean
  is_exit_node: boolean
  exit_node_enabled: boolean
  key_expiry_disabled: boolean
  expires: string | null
  key_expired: boolean
  key_expiring_soon: boolean
}

type Payload = Record<string, unknown> | undefined

/** The summary of a snapshot, or null if there is none, as after a poll that failed. */
export function tailscaleSummary(payload: Payload): TailscaleSummary | null {
  const summary = payload?.summary

  return typeof summary === 'object' && summary !== null ? (summary as TailscaleSummary) : null
}

export function tailscalePayload(payload: Payload): TailscalePayload | null {
  return payload && tailscaleSummary(payload) && Array.isArray(payload.devices)
    ? (payload as unknown as TailscalePayload)
    : null
}

export const DEVICE_FILTERS = [
  { id: 'all', label: 'All' },
  { id: 'online', label: 'Online' },
  { id: 'offline', label: 'Offline' },
  { id: 'exit', label: 'Exit nodes' },
  { id: 'expiring', label: 'Expiring' },
  { id: 'updates', label: 'Updates' },
] as const

export type DeviceFilter = (typeof DEVICE_FILTERS)[number]['id']

const FITS: Record<DeviceFilter, (device: TailscaleDevice) => boolean> = {
  all: () => true,
  online: ({ online }) => online,
  offline: ({ online }) => !online,
  exit: ({ is_exit_node }) => is_exit_node,
  // One that has expired already needs someone even more.
  expiring: ({ key_expired, key_expiring_soon }) => key_expired || key_expiring_soon,
  updates: ({ update_available }) => update_available,
}

export function filterDevices(
  devices: TailscaleDevice[],
  filter: DeviceFilter,
  query: string,
): TailscaleDevice[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)

  return devices.filter((device) => {
    const { hostname, name, user, os, client_version, addresses, tags } = device
    const text = [hostname, name, user, os, client_version, ...addresses, ...tags]
      .join(' ')
      .toLowerCase()

    return FITS[filter](device) && words.every((word) => text.includes(word))
  })
}

/** The same order on the server and in every browser. */
const compareText = (a: string, b: string): number => Number(a > b) - Number(a < b)

/** The devices for a short list: those that are online first, by name. */
export function listedDevices(
  devices: TailscaleDevice[],
  which: 'online' | 'issues' | 'all',
): TailscaleDevice[] {
  return devices
    .filter((device) => (which === 'issues' ? hasIssue(device) : FITS[which](device)))
    .toSorted(
      (a, b) =>
        Number(b.online) - Number(a.online) ||
        compareText(a.hostname, b.hostname) ||
        compareText(a.id, b.id),
    )
}

/** Whether someone has to do something about a device. */
const hasIssue = (device: TailscaleDevice): boolean => FITS.expiring(device) || !device.authorized

/** How many keys someone has to look at. */
export const keyWarnings = ({ keys_expired, keys_expiring_soon }: TailscaleSummary): number =>
  keys_expired + keys_expiring_soon

/** What someone has to do something about, or nothing. */
export function warningsOf(summary: TailscaleSummary, days?: number): string[] {
  const { keys_expired, keys_expiring_soon, unauthorized_count } = summary
  const within = days === undefined ? 'soon' : `within ${days} ${days === 1 ? 'day' : 'days'}`

  return [
    keys_expired > 0 && `${keys_expired} ${keys_expired === 1 ? 'key has' : 'keys have'} expired`,
    keys_expiring_soon > 0 &&
      `${keys_expiring_soon} ${keys_expiring_soon === 1 ? 'key expires' : 'keys expire'} ${within}`,
    unauthorized_count > 0 &&
      `${unauthorized_count} ${unauthorized_count === 1 ? 'device waits' : 'devices wait'} for approval`,
  ].filter((text) => text !== false)
}
