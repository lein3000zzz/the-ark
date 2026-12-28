import { describe, expect, it } from 'vitest'

import type { BookmarkBody, ConnectorBody, ProbeBody, WidgetBody } from '~/api/client'

import { applyEvent, groupBookmarks, staleParts, type OverviewData } from './overview'

const at = (second: number) => new Date(Date.UTC(2026, 0, 1, 0, 0, second)).toISOString()

const probe = (second: number, latency: number | null = 5): ProbeBody => ({
  status: latency === null ? 'error' : 'ok',
  latency_ms: latency,
  checked_at: at(second),
})

const bookmark = (id: string, group = 'Services', last?: ProbeBody) =>
  ({ id, group_name: group, last, recent: [] as BookmarkBody['recent'] }) as BookmarkBody

const data: OverviewData = {
  health: null,
  installation: null,
  widgets: null,
  bookmarks: [bookmark('a'), bookmark('b', 'Media', probe(10))],
  connectors: [{ id: 'c', last_status: 'error', last_error: 'refused' } as ConnectorBody],
  summaries: {},
}

const probed = (id: string, body: ProbeBody) =>
  applyEvent(data, { name: 'bookmark.probe', data: { bookmark_id: id, probe: body } })

const measured = (second: number, online: number) =>
  ({
    name: 'connector.snapshot',
    data: {
      connector_id: 'c',
      snapshot: {
        status: 'ok',
        latency_ms: 3,
        payload: { summary: { nodes_online: online }, guests: [{ vmid: 100 }] },
        recorded_at: at(second),
      },
    },
  }) as const

const probeEvent = (second: number, uptime_24h_pct?: number) =>
  ({
    name: 'bookmark.probe',
    data: { bookmark_id: 'a', probe: probe(second), uptime_24h_pct },
  }) as const

describe('applyEvent', () => {
  it('shows a probe on its bookmark alone', () => {
    const next = probed('a', probe(1, null))

    expect(next.bookmarks![0]).toMatchObject({
      last: { status: 'error' },
      recent: [{ at: at(1), latency_ms: null }],
    })
    expect(next.bookmarks![1]).toBe(data.bookmarks![1])
  })

  it('leaves out what it knows already', () => {
    expect(probed('b', probe(10)).bookmarks![1]).toBe(data.bookmarks![1])
    expect(probed('b', probe(9)).bookmarks![1]).toBe(data.bookmarks![1])
    expect(probed('b', probe(11)).bookmarks![1]!.last).toEqual(probe(11))
  })

  it('takes the uptime along, and keeps it when that is not known', () => {
    const next = applyEvent(data, probeEvent(1, 99.9))

    expect(next.bookmarks![0]!.uptime_24h_pct).toBe(99.9)
    expect(applyEvent(next, probeEvent(2)).bookmarks![0]!.uptime_24h_pct).toBe(99.9)
    expect(applyEvent(next, probeEvent(2, 0)).bookmarks![0]!.uptime_24h_pct).toBe(0)
  })

  it('keeps only the last probes', () => {
    let next = data

    for (let second = 1; second <= 50; second += 1) {
      next = applyEvent(next, {
        name: 'bookmark.probe',
        data: { bookmark_id: 'a', probe: probe(second) },
      })
    }

    expect(next.bookmarks![0]!.recent).toHaveLength(30)
    expect(next.bookmarks![0]!.recent.at(-1)!.at).toBe(at(50))
  })

  it('clears the error of a connector that answers again', () => {
    const next = applyEvent(data, {
      name: 'connector.snapshot',
      data: {
        connector_id: 'c',
        snapshot: { status: 'ok', latency_ms: 3, payload: {}, recorded_at: at(1) },
      },
    })

    expect(next.connectors![0]).toMatchObject({
      last_status: 'ok',
      last_error: '',
      last_polled_at: at(1),
    })
  })

  it('keeps the summary of a connector, and nothing older than what it has', () => {
    const next = applyEvent(applyEvent(data, measured(2, 2)), measured(1, 1))

    expect(next.summaries!.c!.payload).toEqual({ summary: { nodes_online: 2 } })
  })

  it('keeps the lists of a connector that a widget shows', () => {
    const shown: OverviewData = {
      ...data,
      connectors: [{ id: 'c', kind: 'proxmox' } as ConnectorBody],
      widgets: [
        { kind: 'proxmox_overview', config: { show_guests: true } } as unknown as WidgetBody,
      ],
    }

    expect(applyEvent(shown, measured(2, 2)).summaries!.c!.payload).toEqual({
      summary: { nodes_online: 2 },
      guests: [{ vmid: 100 }],
    })
  })

  it('does nothing for parts that could not be loaded', () => {
    const next = applyEvent(
      { ...data, bookmarks: null },
      { name: 'bookmark.probe', data: { bookmark_id: 'a', probe: probe(1) } },
    )

    expect(next.bookmarks).toBeNull()
  })
})

describe('staleParts', () => {
  it('says what to load again', () => {
    expect(staleParts({ name: 'resync', data: {} })).toEqual([
      'widgets',
      'bookmarks',
      'connectors',
      'summaries',
    ])
    expect(staleParts({ name: 'widget.changed', data: { action: 'reordered' } })).toEqual([
      'widgets',
    ])
    expect(staleParts({ name: 'widget.changed', data: { action: 'updated', id: 'a' } })).toEqual([
      'widgets',
      'summaries',
    ])
    expect(
      staleParts({ name: 'bookmark.probe', data: { bookmark_id: 'a', probe: probe(1) } }),
    ).toEqual([])
  })
})

describe('groupBookmarks', () => {
  it('keeps the order, also of groups that are not in one piece', () => {
    const groups = groupBookmarks([bookmark('a', 'Z'), bookmark('b', 'A'), bookmark('c', 'Z')])

    expect(groups.map(([name, entries]) => [name, entries.map(({ id }) => id)])).toEqual([
      ['Z', ['a', 'c']],
      ['A', ['b']],
    ])
  })
})
