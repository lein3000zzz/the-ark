import type { ConnectorBody, PowerRequest } from '~/api/client'

/** What a snapshot of Proxmox has in it. The API's document leaves that to each connector. */
export interface ProxmoxPayload {
  summary: ProxmoxSummary
  nodes: ProxmoxNode[]
  guests: ProxmoxGuest[]
  storage: ProxmoxStorage[]
  capabilities: { allow_power_actions: boolean; can_power_manage: boolean }
}

export interface ProxmoxSummary {
  nodes_total: number
  nodes_online: number
  vms_total: number
  vms_running: number
  lxcs_total: number
  lxcs_running: number
  cpu_pct: number
  mem_used_bytes: number
  mem_total_bytes: number
  mem_pct: number
  disk_used_bytes: number
  disk_total_bytes: number
  disk_pct: number
}

export interface ProxmoxNode {
  name: string
  status: string
  cpu_pct: number
  cpu_cores: number
  cpu_model: string
  load1: number
  load5: number
  load15: number
  mem_used: number
  mem_total: number
  swap_used: number
  swap_total: number
  disk_used: number
  disk_total: number
  uptime_sec: number
  pve_version: string
  kernel: string
}

export interface ProxmoxGuest {
  vmid: number
  name: string
  node: string
  type: 'qemu' | 'lxc'
  status: string
  cpu_pct: number
  cpus: number
  mem_used: number
  mem_total: number
  disk_used: number
  disk_total: number
  net_in: number
  net_out: number
  disk_read: number
  disk_write: number
  uptime_sec: number
  tags: string[]
  template: boolean
}

export interface ProxmoxStorage {
  storage: string
  node: string
  type: string
  status: string
  used_bytes: number
  total_bytes: number
  shared: boolean
  content: string[]
}

type Payload = Record<string, unknown> | undefined

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

/** The summary of a snapshot, or null if there is none, as after a poll that failed. */
export function proxmoxSummary(payload: Payload): ProxmoxSummary | null {
  return isObject(payload?.summary) ? (payload.summary as unknown as ProxmoxSummary) : null
}

export function proxmoxPayload(payload: Payload): ProxmoxPayload | null {
  return payload &&
    proxmoxSummary(payload) &&
    isObject(payload.capabilities) &&
    [payload.nodes, payload.guests, payload.storage].every(Array.isArray)
    ? (payload as unknown as ProxmoxPayload)
    : null
}

/** What tells a guest from all others, as the links from the search have it. */
export const guestKey = ({ node, type, vmid }: ProxmoxGuest): string => `${node}/${type}/${vmid}`

export const TYPE_LABELS: Record<ProxmoxGuest['type'], string> = { qemu: 'VM', lxc: 'LXC' }

export type GuestState = 'all' | 'running' | 'stopped'
export type GuestType = 'all' | ProxmoxGuest['type']

export interface GuestFilter {
  query: string
  state: GuestState
  type: GuestType
  /** The name of a node, or nothing for all of them. */
  node: string
}

/** The guests that fit. A template is neither running nor stopped. */
export function filterGuests(guests: ProxmoxGuest[], filter: GuestFilter): ProxmoxGuest[] {
  const words = filter.query.toLowerCase().split(/\s+/).filter(Boolean)

  return guests.filter((guest) => {
    const text = [guest.name, guest.vmid, guest.node, guest.status, ...guest.tags]
      .join(' ')
      .toLowerCase()

    return (
      (filter.state === 'all' || (!guest.template && guest.status === filter.state)) &&
      (filter.type === 'all' || guest.type === filter.type) &&
      (filter.node === '' || guest.node === filter.node) &&
      words.every((word) => text.includes(word))
    )
  })
}

export type PowerAction = PowerRequest['action']

/** What makes sense for a guest as it is. */
export function actionsFor({ status, template }: ProxmoxGuest): PowerAction[] {
  if (template || status === 'unknown') {
    return []
  }

  switch (status) {
    case 'stopped':
      return ['start']
    case 'running':
      return ['reboot', 'shutdown', 'stop']
    default:
      // Paused, or on its way to another state.
      return ['stop']
  }
}

/** Whether the guest is off afterwards. The API wants its name typed for that. */
export const isDestructive = (action: PowerAction): boolean =>
  action === 'stop' || action === 'shutdown'

/** Why guests cannot be started and stopped from here, or null if they can. */
export function readOnlyReason(
  connector: ConnectorBody,
  { allow_power_actions, can_power_manage }: ProxmoxPayload['capabilities'],
  /** When that was read. */
  readAt: string,
): string | null {
  // What was read last may be from before someone turned them off.
  if (!allow_power_actions || connector.config.allow_power_actions !== true) {
    return 'Power actions are turned off for this connector.'
  }

  if (!can_power_manage) {
    return 'The API token has no VM.PowerMgmt right on /vms.'
  }

  if (!connector.enabled) {
    return 'This connector is paused.'
  }

  if (Date.parse(readAt) < Date.parse(connector.updated_at)) {
    return 'This connector was not read since it was changed.'
  }

  return connector.last_status === 'error' ? 'Proxmox does not answer.' : null
}

/** The metrics of a node have its name in their keys, which the API writes like this. */
export const nodeMetric = (node: string, metric: 'cpu_pct' | 'mem_pct' | 'load1'): string =>
  `node.${node.replace(/[^A-Za-z0-9_-]/gu, '_')}.${metric}`
