import { describe, expect, it } from 'vitest'

import {
  createServerClient,
  type ConnectorBody,
  type LiveEvents,
  type SnapshotBody,
} from '~/api/client'

import {
  applyToPage,
  fetchConnectorPage,
  isStale,
  mergePage,
  type ConnectorPageData,
} from './connector-page'
import { fetchPart, mergeOverview, type OverviewData } from './overview'
import {
  actionsFor,
  busiestGuests,
  distinctPools,
  filterGuests,
  guestKey,
  hostMemory,
  isDestructive,
  isMemoryGuessed,
  nodeMetric,
  proxmoxPayload,
  readOnlyReason,
  type GuestFilter,
  type ProxmoxGuest,
  type ProxmoxStorage,
} from './proxmox'
import {
  filterDevices,
  listedDevices,
  tailscalePayload,
  warningsOf,
  type TailscaleDevice,
  type TailscaleSummary,
} from './tailscale'
import { formatBytes, formatDuration, formatPercent, plural, share } from './units'

const at = (second: number) => new Date(Date.UTC(2026, 0, 1, 0, 0, second)).toISOString()

const connector = (id: string, more: Partial<ConnectorBody> = {}) =>
  ({
    id,
    kind: 'proxmox',
    name: id,
    enabled: true,
    config: { allow_power_actions: true },
    updated_at: at(1),
    last_status: 'ok',
    last_error: '',
    ...more,
  }) as ConnectorBody

const snapshot = (second: number, status: SnapshotBody['status'] = 'ok'): SnapshotBody => ({
  status,
  latency_ms: 1,
  payload: status === 'error' ? {} : { summary: { nodes_online: second }, nodes: [1, 2, 3] },
  recorded_at: at(second),
})

/** An API with these connectors, each with the snapshot under its ID. */
function api(connectors: ConnectorBody[], snapshots: Record<string, SnapshotBody> = {}) {
  const asked: string[] = []
  const client = createServerClient(
    new Request('http://ark.example.com/proxmox'),
    async (request) => {
      const id = new URL(request.url).pathname.split('/')[4]

      asked.push(id ?? 'list')

      return Response.json(
        id
          ? {
              connector: connectors.find((candidate) => candidate.id === id),
              snapshot: snapshots[id],
            }
          : { connectors, available: [] },
      )
    },
  )

  return { client, asked }
}

describe('fetchConnectorPage', () => {
  const all = [connector('t', { kind: 'tailscale' }), connector('a'), connector('b')]

  it('opens the connector that was asked for, or the first of its kind', async () => {
    const { client } = api(all, { a: snapshot(1), b: snapshot(2) })

    expect(await fetchConnectorPage(client, 'proxmox', 'b')).toEqual({
      connectors: [all[1], all[2]],
      selected: 'b',
      shown: snapshot(2),
    })
    expect((await fetchConnectorPage(client, 'proxmox', null)).selected).toBe('a')
    expect((await fetchConnectorPage(client, 'proxmox', 'gone')).selected).toBe('a')
    expect((await fetchConnectorPage(client, 'proxmox', 't')).selected).toBe('a')
  })

  it('has nothing to show without a connector, an answer or a snapshot', async () => {
    const none = { selected: null, shown: null }
    const failing = createServerClient(new Request('http://ark.example.com/'), async () =>
      Response.json({}, { status: 500 }),
    )

    expect(await fetchConnectorPage(api([]).client, 'proxmox', 'x')).toEqual({
      connectors: [],
      ...none,
    })
    expect((await fetchConnectorPage(failing, 'proxmox', null)).connectors).toBeNull()

    const broken = createServerClient(new Request('http://ark.example.com/'), async ({ url }) =>
      url.endsWith('/connectors')
        ? Response.json({ connectors: [connector('a')], available: [] })
        : Response.json({}, { status: 503 }),
    )

    expect(await fetchConnectorPage(broken, 'proxmox', 'a')).toMatchObject({
      selected: 'a',
      failed: true,
    })

    const { client } = api([connector('a')], { a: snapshot(1, 'error') })
    expect((await fetchConnectorPage(client, 'proxmox', 'a')).shown).toBeNull()
  })
})

describe('the page of a connector', () => {
  const page: ConnectorPageData = {
    connectors: [connector('a'), connector('b')],
    selected: 'a',
    shown: snapshot(5),
  }
  const measured = (id: string, body: SnapshotBody, reason?: string) =>
    applyToPage(page, {
      name: 'connector.snapshot',
      data: { connector_id: id, snapshot: body, reason } as LiveEvents['connector.snapshot'],
    })

  it('shows what is new about its connector', () => {
    expect(measured('a', snapshot(6)).shown).toEqual(snapshot(6))
    expect(measured('a', snapshot(4)).shown).toBe(page.shown)
  })

  it('notes the state of the others without showing them', () => {
    const next = measured('b', snapshot(6, 'degraded'), 'a node is down')

    expect(next.shown).toBe(page.shown)
    expect(next.connectors![1]).toMatchObject({
      last_status: 'degraded',
      last_error: 'a node is down',
    })
  })

  it('keeps what there was when a poll fails', () => {
    const next = measured('a', snapshot(6, 'error'), 'no answer in time')

    expect(next.shown).toBe(page.shown)
    expect(next.connectors![0]).toMatchObject({
      last_status: 'error',
      last_error: 'no answer in time',
    })
  })

  it('takes over what was loaded again', () => {
    const fresh = { ...page, shown: snapshot(7) }

    expect(mergePage(page, fresh)).toEqual(fresh)
    expect(mergePage(page, { ...page, shown: null }).shown).toBe(page.shown)
    expect(mergePage(page, { ...page, selected: 'b', shown: null }).shown).toBeNull()
    expect(mergePage(page, { connectors: null, selected: 'a', shown: null })).toBe(page)
  })

  it('is loaded again when a connector was changed', () => {
    expect(isStale({ name: 'connector.changed', data: { action: 'updated', id: 'a' } })).toBe(true)
    expect(isStale({ name: 'resync', data: {} })).toBe(true)
    expect(isStale({ name: 'widget.changed', data: { action: 'updated' } })).toBe(false)
  })
})

describe('the summaries of the overview', () => {
  it('keep what there was of a connector that could not be loaded again', () => {
    const before = { summaries: { a: snapshot(1), b: snapshot(1) } } as unknown as OverviewData

    expect(mergeOverview(before, { summaries: { a: null, c: null }, bookmarks: null })).toEqual({
      summaries: { a: snapshot(1), c: null },
    })
    expect(mergeOverview(before, { summaries: null })).toEqual(before)
  })

  it('leave out the machines, and connectors that are paused', async () => {
    const { client, asked } = api(
      [
        connector('a'),
        connector('g', { kind: 'grafana' }),
        connector('off', { enabled: false }),
        connector('new'),
      ],
      { a: snapshot(1) },
    )

    const summaries = await fetchPart(client, 'summaries')
    const overview = {
      widgets: [{ kind: 'proxmox_overview', config: {} }],
      connectors: [connector('a')],
    } as unknown as OverviewData

    expect(asked).toEqual(['list', 'a', 'g', 'new'])
    expect(mergeOverview(overview, { summaries }).summaries).toEqual({
      a: { ...snapshot(1), payload: { summary: { nodes_online: 1 } } },
    })
  })

  it('have the machines as soon as a widget shows them, and as long as it does', () => {
    const overview = (config: object) =>
      ({
        widgets: [{ kind: 'proxmox_overview', config }],
        connectors: [connector('a'), connector('b')],
        summaries: { a: snapshot(1), b: snapshot(1) },
      }) as unknown as OverviewData
    const short = { ...snapshot(1), payload: { summary: { nodes_online: 1 } } }
    const all = overview({ show_nodes: true })

    expect(mergeOverview(all, {}).summaries).toEqual({ a: snapshot(1), b: snapshot(1) })
    expect(mergeOverview(all, {}).summaries!.a).toBe(all.summaries!.a)
    expect(mergeOverview(overview({ show_nodes: true, connector_id: 'b' }), {}).summaries).toEqual({
      a: short,
      b: snapshot(1),
    })
    expect(mergeOverview(all, { widgets: overview({}).widgets }).summaries).toEqual({
      a: short,
      b: short,
    })
  })
})

const guest = (vmid: number, more: Partial<ProxmoxGuest> = {}) =>
  ({
    vmid,
    name: `guest-${vmid}`,
    node: 'pve1',
    type: 'qemu',
    status: 'running',
    tags: [],
    template: false,
    ...more,
  }) as unknown as ProxmoxGuest

const memory = (mem_used: number, mem_host?: number, more = {}) =>
  guest(1, { mem_used, mem_host, ...more })

const pool = (storage: string, node: string, shared: boolean, status = 'available') =>
  ({ storage, node, shared, status }) as ProxmoxStorage

describe('guests', () => {
  const guests = [
    guest(100, { name: 'Web', tags: ['prod'] }),
    guest(101, { status: 'stopped', node: 'pve2' }),
    guest(200, { type: 'lxc' }),
    guest(900, { status: 'stopped', template: true }),
  ]
  const every: GuestFilter = { query: '', state: 'all', type: 'all', node: '' }
  const found = (filter: Partial<GuestFilter>) =>
    filterGuests(guests, { ...every, ...filter }).map(({ vmid }) => vmid)

  it('are found by every filter at once', () => {
    expect(found({})).toEqual([100, 101, 200, 900])
    expect(found({ state: 'running' })).toEqual([100, 200])
    expect(found({ state: 'stopped' })).toEqual([101])
    expect(found({ type: 'lxc' })).toEqual([200])
    expect(found({ node: 'pve2' })).toEqual([101])
    expect(found({ query: 'WEB prod' })).toEqual([100])
    expect(found({ query: '20' })).toEqual([200])
    expect(found({ query: 'web', type: 'lxc' })).toEqual([])
  })

  it('say how much memory they take up on their node, if that is something else', () => {
    const GiB = 1024 ** 3

    expect(hostMemory(memory(GiB, 4 * GiB))).toBe(4 * GiB)
    expect(hostMemory(memory(4 * GiB, GiB))).toBe(GiB)
    expect(hostMemory(memory(GiB, GiB + 60 * 1024 ** 2))).toBeNull()
    expect(hostMemory(memory(64 * GiB, 65 * GiB))).toBeNull()
    expect(hostMemory(memory(GiB))).toBeNull()
    expect(hostMemory(memory(0, 4 * GiB, { status: 'stopped' }))).toBeNull()

    expect(isMemoryGuessed(memory(GiB, GiB))).toBe(true)
    expect(isMemoryGuessed(memory(GiB, GiB + 1))).toBe(false)
    expect(isMemoryGuessed(memory(GiB))).toBe(false)
    expect(isMemoryGuessed(memory(GiB, GiB, { type: 'lxc' }))).toBe(false)
  })

  it('are listed by how busy they are, without the templates', () => {
    const busy = [
      guest(1, { cpu_pct: 5, mem_used: 1 }),
      guest(2, { cpu_pct: 0, mem_used: 9, status: 'stopped' }),
      guest(3, { cpu_pct: 5, mem_used: 2 }),
      guest(4, { cpu_pct: 50, mem_used: 0 }),
      guest(5, { cpu_pct: 99, mem_used: 0, template: true }),
    ]

    expect(busiestGuests(busy, 'running').map(({ vmid }) => vmid)).toEqual([4, 3, 1])
    expect(busiestGuests(busy, 'all').map(({ vmid }) => vmid)).toEqual([4, 3, 1, 2])
  })

  it('share storage, which counts once', () => {
    const pools = [
      pool('nas', 'a', true, 'unknown'),
      pool('local', 'a', false),
      pool('nas', 'b', true),
      pool('local', 'b', false),
      pool('nas', 'c', true),
      pool('lost', 'a', true, 'unknown'),
    ]

    expect(distinctPools(pools)).toEqual([pools[1], pools[2], pools[3], pools[5]])
  })

  it('have the key that links lead to', () => {
    expect(guestKey(guests[2]!)).toBe('pve1/lxc/200')
  })

  it('offer what makes sense for their state', () => {
    expect(actionsFor(guest(1))).toEqual(['reboot', 'shutdown', 'stop'])
    expect(actionsFor(guest(1, { status: 'stopped' }))).toEqual(['start'])
    expect(actionsFor(guest(1, { status: 'paused' }))).toEqual(['stop'])
    expect(actionsFor(guest(1, { status: 'unknown' }))).toEqual([])
    expect(actionsFor(guests[3]!)).toEqual([])
    expect((['start', 'reboot', 'shutdown', 'stop'] as const).filter(isDestructive)).toEqual([
      'shutdown',
      'stop',
    ])
  })

  it('are read-only unless everything allows more', () => {
    const both = { allow_power_actions: true, can_power_manage: true }

    const reason = (more: Partial<ConnectorBody>, able = both, second = 2) =>
      readOnlyReason(connector('a', more), able, at(second))

    expect(reason({})).toBeNull()
    expect(reason({ config: { allow_power_actions: false } })).toContain('turned off')
    expect(reason({}, both, 0)).toContain('not read since')
    expect(reason({}, { ...both, allow_power_actions: false })).toContain('turned off')
    expect(reason({}, { ...both, can_power_manage: false })).toContain('VM.PowerMgmt')
    expect(reason({ enabled: false })).toContain('paused')
    expect(reason({ last_status: 'error' })).toContain('not answer')
  })

  it('do not come from a snapshot of another shape', () => {
    expect(proxmoxPayload({})).toBeNull()
    expect(proxmoxPayload(undefined)).toBeNull()
    expect(proxmoxPayload({ summary: {}, nodes: [], guests: [], storage: [] })).toBeNull()
    expect(
      proxmoxPayload({ summary: {}, nodes: [], guests: [], storage: [], capabilities: {} }),
    ).not.toBeNull()
  })

  it('have nodes whose metrics are named as the API does', () => {
    expect(nodeMetric('pve-1.lan', 'load1')).toBe('node.pve-1_lan.load1')
  })
})

const device = (id: string, more: Partial<TailscaleDevice> = {}) =>
  ({
    id,
    hostname: id,
    name: `${id}.tail1.ts.net`,
    user: 'ada@example.com',
    os: 'linux',
    client_version: '1.80.0',
    addresses: [],
    tags: [],
    online: true,
    ...more,
  }) as unknown as TailscaleDevice

const summary = (keys_expired: number, keys_expiring_soon: number, unauthorized_count: number) =>
  ({ keys_expired, keys_expiring_soon, unauthorized_count }) as TailscaleSummary

describe('devices', () => {
  const devices = [
    device('nas', { addresses: ['100.64.0.2'], tags: ['tag:server'], is_exit_node: true }),
    device('phone', { online: false, key_expiring_soon: true }),
    device('old', { online: false, key_expired: true, update_available: true }),
  ]
  const found = (...[filter, query = '']: [Parameters<typeof filterDevices>[1], string?]) =>
    filterDevices(devices, filter, query).map(({ id }) => id)

  it('are found by a filter and by words', () => {
    expect(found('all')).toEqual(['nas', 'phone', 'old'])
    expect(found('online')).toEqual(['nas'])
    expect(found('offline')).toEqual(['phone', 'old'])
    expect(found('exit')).toEqual(['nas'])
    expect(found('expiring')).toEqual(['phone', 'old'])
    expect(found('updates')).toEqual(['old'])
    expect(found('all', '100.64 SERVER')).toEqual(['nas'])
    expect(found('online', 'phone')).toEqual([])
  })

  it('are listed with those online first, or only those with an issue', () => {
    const some = [
      device('z', { authorized: true }),
      device('off', { online: false, authorized: true }),
      device('b', { authorized: false }),
      device('a', { authorized: true, key_expiring_soon: true }),
    ]
    const listed = (which: Parameters<typeof listedDevices>[1]) =>
      listedDevices(some, which).map(({ id }) => id)

    expect(listed('all')).toEqual(['a', 'b', 'z', 'off'])
    expect(listed('online')).toEqual(['a', 'b', 'z'])
    expect(listed('issues')).toEqual(['a', 'b'])

    const same = ['2', '1'].map((id) => device(id, { hostname: 'localhost' }))

    expect(listedDevices(same, 'all')).toEqual(listedDevices(same.toReversed(), 'all'))
  })

  it('that need someone are counted in words', () => {
    expect(warningsOf(summary(0, 0, 0), 14)).toEqual([])
    expect(warningsOf(summary(1, 1, 1), 1)).toEqual([
      '1 key has expired',
      '1 key expires within 1 day',
      '1 device waits for approval',
    ])
    expect(warningsOf(summary(2, 2, 2), 14)).toEqual([
      '2 keys have expired',
      '2 keys expire within 14 days',
      '2 devices wait for approval',
    ])
  })

  it('do not come from a snapshot of another shape', () => {
    expect(tailscalePayload({})).toBeNull()
    expect(tailscalePayload({ summary: {} })).toBeNull()
    expect(tailscalePayload({ summary: {}, devices: [] })).not.toBeNull()
  })
})

describe('units', () => {
  it('writes amounts of data', () => {
    expect([0, 1023, 1024, 1536, 1024 ** 2 * 20.9, 1024 ** 3 * 1023.99].map(formatBytes)).toEqual([
      '0 B',
      '1023 B',
      '1 KiB',
      '1.5 KiB',
      '20 MiB',
      '1023 GiB',
    ])
    expect(formatBytes(-1)).toBe('0 B')
    expect(formatBytes(2 ** 53)).toBe('8 PiB')
  })

  it('writes times by their two largest parts', () => {
    expect([5, 60, 3600 * 2 + 61, 86400 * 12 + 3600 * 3].map(formatDuration)).toEqual([
      '5 s',
      '1 min',
      '2 h 1 min',
      '12 d 3 h',
    ])
  })

  it('writes shares', () => {
    expect([0, 0.123, 9.96, 62.5].map(formatPercent)).toEqual(['0%', '0.1%', '10%', '63%'])
    expect(share(1, 0)).toBe(0)
    expect(share(1, 4)).toBe(25)
    expect(plural(1, 'node')).toBe('1 node')
    expect(plural(2, 'node')).toBe('2 nodes')
  })
})
