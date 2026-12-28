import { renderToStaticMarkup } from 'react-dom/server'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it } from 'vitest'

import type { BookmarkBody, ConnectorBody, HealthReport, WidgetBody } from '~/api/client'
import { reportOf } from '~/lib/updates.fixture'
import { displayOf } from '~/lib/widget-config'
import type { WidgetKind } from '~/lib/widgets'

import { Bookmarks } from './bookmarks'
import { ConnectorSummary } from './connector-summary'
import { DisplaySettings } from './display-settings'
import { SystemHealth, UpdatePill } from './system-health'
import { WidgetGrid } from './widget-grid'

/** Renders as the server does, inside a page. */
function render(element: React.ReactNode) {
  const router = createMemoryRouter([{ path: '/', element }])

  return renderToStaticMarkup(<RouterProvider router={router} />)
}

const bookmark: BookmarkBody = {
  id: 'a',
  group_name: 'Media',
  title: 'Films',
  url: 'https://films.example.com',
  description: '<b>bold</b>',
  icon: '🎬',
  probe: { type: 'http', interval_sec: 60 },
  probe_assertions: {},
  last: {
    status: 'degraded',
    latency_ms: 42,
    http_status: 404,
    reason: 'answered 404 Not Found',
    checked_at: '2026-01-02T03:04:05Z',
  },
  recent: [
    { at: '2026-01-02T03:03:05Z', latency_ms: 40 },
    { at: '2026-01-02T03:04:05Z', latency_ms: 42 },
  ],
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
}

const bookmarks = (
  entries: BookmarkBody[] | null,
  group?: string,
  editing = false,
  config?: WidgetBody['config'],
) =>
  render(
    <Bookmarks
      bookmarks={entries}
      group={group}
      config={config}
      editing={editing}
      onChanged={async () => {}}
    />,
  )

describe('Bookmarks', () => {
  it('shows a link and how its service is doing', () => {
    const html = bookmarks([bookmark])

    expect(html).toContain('href="https://films.example.com/"')
    expect(html).toContain('rel="noreferrer"')
    expect(html).toContain('Degraded')
    expect(html).toContain('42 ms')
    expect(html).toContain('answered 404 Not Found')
    expect(html).toContain('03:04:05 UTC')
    expect(html).toContain('Latency of the last 2 checks')
    expect(html).toContain('&lt;b&gt;bold&lt;/b&gt;')
  })

  it('makes no link and no picture of an address that is not on the web', () => {
    const html = bookmarks([{ ...bookmark, url: 'javascript:alert(1)', icon: 'javascript:x' }])

    expect(html).not.toContain('href="javascript')
    expect(html).not.toContain('<img')
  })

  it('shows one group, or that there is nothing', () => {
    expect(bookmarks([bookmark], 'Media')).toContain('Films')
    expect(bookmarks([bookmark], 'Tools')).toContain('There are no bookmarks in Tools.')
    expect(bookmarks([])).toContain('Links to your services go here')
    expect(bookmarks(null)).toContain('could not be loaded')
  })

  it('leaves out the state of what is not checked', () => {
    const html = bookmarks([
      { ...bookmark, probe: { type: 'none', interval_sec: 60 }, last: undefined, recent: [] },
    ])

    expect(html).not.toContain('Unknown')
    expect(html).not.toContain('Check Films now')
    expect(html).not.toContain('Alert me')
  })

  it.each(['cards', 'status'])('leads to an alert about each that is checked, as %s', (layout) => {
    const html = bookmarks([bookmark], undefined, false, { layout })

    expect(html).toContain('aria-label="Alert me about Films"')
    expect(html).toContain(
      'href="/alerts?tab=rules&amp;new=1&amp;source_kind=bookmark&amp;source_id=a"',
    )
    expect(bookmarks([bookmark], undefined, true, { layout })).not.toContain('Alert me')
  })

  it.each(['cards', 'status'])('says once what was not as expected, as %s', (layout) => {
    const failed = (reason: string | undefined, assertion_error: string) =>
      bookmarks(
        [{ ...bookmark, last: { ...bookmark.last!, reason, assertion_error } }],
        'Media',
        false,
        {
          layout,
        },
      )

    expect(failed('no canary', 'no canary').match(/no canary/g)).toHaveLength(1)
    expect(failed(undefined, 'no canary').match(/no canary/g)).toHaveLength(1)
    expect(failed('answered 404', 'no canary')).toMatch(/answered 404.*no canary/)
  })
})

const secure = (days: number): BookmarkBody => ({
  ...bookmark,
  uptime_24h_pct: 99.3,
  last: {
    ...bookmark.last!,
    // A little more than the days, which are counted in whole ones.
    tls_expires_at: new Date(Date.UTC(2026, 0, 2 + days, 4)).toISOString(),
  },
})

const board = (entry: BookmarkBody, config = {}, editing = false) =>
  bookmarks([entry], undefined, editing, { layout: 'status', ...config })

describe('the status board', () => {
  it('has all there is to know of a service in a row', () => {
    const html = board(secure(62))

    expect(html).toContain('href="https://films.example.com/"')
    expect(html).toContain('Degraded')
    expect(html).toContain('404')
    expect(html).toContain('99.3%')
    expect(html).toContain('TLS 62d')
    expect(html).not.toContain('border-dashed border-destructive text-destructive" title="The cert')
    expect(html).toContain('42 ms')
    expect(html).toContain('answered 404 Not Found')
    expect(html).toContain('Latency of the last 2 checks')
    expect(html).toContain('aria-label="Check Films now"')
    expect(html).not.toContain('&lt;b&gt;bold')
    expect(board(secure(62), { density: 'detailed' })).toContain('&lt;b&gt;bold&lt;/b&gt;')
  })

  it('warns of a certificate that ends', () => {
    expect(board(secure(13))).toMatch(/border-dashed border-destructive[^>]*>TLS 13d</)
    expect(board(secure(-3))).toMatch(/border-destructive text-destructive[^>]*>TLS expired</)
    expect(board(secure(-3))).toContain('The certificate ended on 2025-12-30')
  })

  it('leaves out what is turned off, or not known', () => {
    const off = {
      show_uptime: false,
      show_tls: false,
      show_latency: false,
      show_sparklines: false,
    }
    const html = board(secure(62), off)

    expect(html).toContain('Films')
    expect(html).toContain('Degraded')
    expect(html).not.toMatch(/99\.3%|TLS|42 ms|Latency of the last/)

    const unknown = board({ ...bookmark, last: undefined, recent: [] })

    expect(unknown).toContain('Unknown')
    expect(unknown).not.toMatch(/TLS|%|\d ms/)

    const unwatched = board({
      ...secure(62),
      last: undefined,
      probe: { type: 'none', interval_sec: 60 },
    })

    expect(unwatched).not.toMatch(/99\.3%|Unknown|Check Films/)
  })

  it('can be put in another order, and be of one group', () => {
    expect(board(secure(1), {}, true)).toContain('aria-label="Move Films on"')
    expect(bookmarks([bookmark], 'Tools', false, { layout: 'status' })).toContain(
      'There are no bookmarks in Tools.',
    )
  })

  it('is not how the cards look until someone wants it', () => {
    const cards = bookmarks([secure(62)])

    expect(cards).toBe(bookmarks([secure(62)], undefined, false, {}))
    expect(cards).not.toMatch(/99\.3%|TLS/)
    expect(cards).toContain('checked at')

    const compact = bookmarks([secure(62)], undefined, false, { density: 'compact' })

    expect(compact).toContain('Degraded')
    expect(compact).not.toMatch(/checked at|Latency of the last|&lt;b&gt;/)

    const detailed = bookmarks([secure(62)], undefined, false, { density: 'detailed' })

    expect(detailed).toContain('99.3%')
    expect(detailed).toContain('TLS 62d')
  })
})

const connector = {
  id: 'c',
  kind: 'proxmox',
  name: 'Home',
  enabled: true,
  last_status: 'error',
  last_error: 'no answer in time',
  last_polled_at: '2026-01-02T03:04:05Z',
} as ConnectorBody

const summaryAt = (density: string) =>
  render(
    <ConnectorSummary
      connectors={[{ ...connector, poll_interval_sec: 30 }]}
      summaries={{
        c: {
          status: 'error',
          latency_ms: 87,
          payload: {},
          recorded_at: '2026-01-02T03:04:05Z',
        },
      }}
      config={{ density }}
    />,
  )

describe('ConnectorSummary', () => {
  it('shows each connector and why it is down', () => {
    const html = render(<ConnectorSummary connectors={[connector]} />)

    expect(html).toContain('Home')
    expect(html).toContain('Down')
    expect(html).toContain('no answer in time')
  })

  it('does not call one that is paused down', () => {
    const html = render(<ConnectorSummary connectors={[{ ...connector, enabled: false }]} />)

    expect(html).toContain('Paused')
    expect(html).not.toContain('Down')
  })

  it('says when there are none', () => {
    expect(render(<ConnectorSummary connectors={[]} />)).toContain('Nothing is connected yet')
  })

  it('says as much as it is told to', () => {
    expect(summaryAt('compact')).toContain('Down')
    expect(summaryAt('compact')).not.toMatch(/no answer in time|read at|87 ms/)
    expect(summaryAt('standard')).toContain('read at 03:04:05 UTC')
    expect(summaryAt('standard')).not.toContain('87 ms')
    expect(summaryAt('detailed')).toContain('87 ms')
    expect(summaryAt('detailed')).toContain('2026-01-02 03:04 UTC')
    expect(summaryAt('detailed')).toContain('30 s')
    expect(summaryAt('detailed')).toContain('no answer in time')
  })
})

describe('SystemHealth', () => {
  const report: HealthReport = {
    status: 'ok',
    timestamp: '2026-01-02T03:04:05Z',
    database: { status: 'up', latencyMs: 3.2 },
  } as HealthReport
  const health = (config?: WidgetBody['config']) =>
    render(
      <SystemHealth
        health={report}
        installation={{ version: '1.0.0', commit: 'abcdef1234' } as never}
        config={config}
      />,
    )

  it('shows what is chosen', () => {
    for (const text of ['Operational', '3.2 ms', 'Live updates', '1.0.0', 'abcdef1', '03:04:05']) {
      expect(health()).toContain(text)
    }

    expect(health({ show_version: false })).not.toContain('1.0.0')
    expect(health({ show_db_latency: false })).not.toContain('3.2 ms')
    expect(health({ density: 'compact' })).toContain('Operational')
    expect(health({ density: 'compact' })).not.toContain('<dt>')
    expect(health({ density: 'compact', show_version: true })).toContain('1.0.0')
  })

  it('leads to a newer release, if there is one', () => {
    const pill = render(<UpdatePill report={reportOf()} />)

    expect(pill).toContain('Update to v1.1.0')
    expect(pill).toContain('href="/settings?tab=updates"')
    expect(render(<UpdatePill report={reportOf({ update_available: false })} />)).toBe('')
    expect(render(<UpdatePill report={reportOf({ current_version: 'dev' })} />)).toBe('')
    expect(render(<UpdatePill report={null} />)).toBe('')
  })
})

describe('DisplaySettings', () => {
  const lab = { ...connector, id: 'c2', name: 'Lab' }
  const settings = (kind: WidgetKind, config: object, pin = '', connectors = [lab]) =>
    render(
      <DisplaySettings
        kind={kind}
        connectors={[
          connector,
          ...connectors,
          { ...connector, id: 'g', kind: 'grafana', name: 'G' },
        ]}
        display={displayOf(kind, { ...config })}
        onDisplay={() => {}}
        pin={pin}
        onPin={() => {}}
      />,
    )

  it('offers the densities and every setting of the widget', () => {
    const html = settings('proxmox_overview', { density: 'detailed', show_nodes: false })

    expect(html).toMatch(/aria-pressed="true"[^>]*>Detailed</)
    expect(html).toMatch(/aria-pressed="false"[^>]*>Compact</)
    expect(html.match(/role="switch"/g)).toHaveLength(5)
    expect(html.match(/checked=""/g)).toHaveLength(4)
    expect(html).toMatch(/aria-pressed="true"[^>]*>10</)
    expect(settings('proxmox_overview', {})).not.toContain('How many guests')
  })

  it('offers the connectors of the right kind', () => {
    const html = settings('proxmox_overview', {}, 'c2')

    expect(html).toContain('>All connectors</option>')
    expect(html).toContain('<option value="c">Home</option>')
    expect(html).toContain('<option value="c2" selected="">Lab</option>')
    expect(html).not.toContain('value="g"')
    expect(settings('proxmox_overview', {}, 'x')).toContain('>One that is gone</option>')
    expect(settings('bookmarks', {})).not.toContain('All connectors')
    expect(settings('system_health', {})).not.toContain('All connectors')
  })
})

const place = (grid_x: number, grid_y: number, grid_w: number, grid_h: number) => ({
  grid_x,
  grid_y,
  grid_w,
  grid_h,
})

describe('WidgetGrid', () => {
  const widgets = [
    { id: 'c', kind: 'connector_summary', title: 'Systems', ...place(0, 4, 12, 3) },
    { id: 'b', kind: 'bookmarks', title: 'Links', ...place(3, 0, 9, 4) },
    { id: 'a', kind: 'system_health', title: 'Health', ...place(0, 0, 3, 3) },
  ] as WidgetBody[]
  const grid = (editing: boolean) =>
    render(
      <WidgetGrid
        widgets={widgets}
        editing={editing}
        render={({ kind }) => <p>{kind}</p>}
        onEdit={() => {}}
        shareAt={({ kind }) => (kind === 'connector_summary' ? null : `/embeds?new=${kind}`)}
        reload={async () => {}}
      />,
    )

  it('has every widget in its cells already on the server', () => {
    const html = grid(false)

    expect(html).toContain('--column:1 / span 3;--row:1 / span 3')
    expect(html).toContain('--column:4 / span 9;--row:1 / span 4')
    expect(html).toContain('--column:1 / span 12;--row:5 / span 3')
    expect(html).toContain('<p>system_health</p>')
  })

  it('has them in the order in which they are read', () => {
    const titles = [...grid(false).matchAll(/id="widget-(\w)"/g)].map(([, id]) => id)

    expect(titles).toEqual(['a', 'b', 'c'])
  })

  it('shows nothing of the editor to whoever only looks', () => {
    const html = grid(false)

    expect(html).not.toMatch(/Arrange|Resize|Edit |popover|data-editing|touch-none/)
    expect(html).toContain('href="/embeds?new=bookmarks"')
    expect(html).toContain('aria-label="Share or embed Links"')
    expect(html).not.toContain('Share or embed Systems')
  })

  it('leads to an alert about what a widget shows, but not while it is arranged', () => {
    const html = grid(false)

    expect(html).toContain('href="/alerts?tab=rules&amp;new=1&amp;source_kind=bookmark"')
    expect(html).toContain('href="/alerts?tab=rules&amp;new=1&amp;source_kind=connector"')
    expect(html.match(/Alert me about/g)).toHaveLength(4)
    expect(grid(true)).not.toContain('Alert me')
  })

  it('has a handle for the pointer and one for the keys on every widget', () => {
    const html = grid(true)

    for (const title of ['Health', 'Links', 'Systems']) {
      expect(html).toContain(`aria-label="Arrange ${title}"`)
      expect(html).toContain(`aria-label="Resize ${title}"`)
      expect(html).toContain(`aria-label="Edit ${title}"`)
    }

    for (const label of ['Move left', 'Move up', 'Narrower', 'Taller']) {
      expect(html).toContain(`aria-label="${label}"`)
    }

    expect(html.match(/popover="auto"/g)).toHaveLength(1)
    expect(html).toContain('data-editing="true"')
    expect(html).not.toContain('Share or embed')
  })
})
