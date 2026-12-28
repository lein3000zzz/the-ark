import { renderToStaticMarkup } from 'react-dom/server'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { describe, expect, it } from 'vitest'

import type { BookmarkBody, ConnectorBody, WidgetBody } from '~/api/client'

import { Bookmarks } from './bookmarks'
import { ConnectorSummary } from './connector-summary'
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

const bookmarks = (entries: BookmarkBody[] | null, group?: string, editing = false) =>
  render(
    <Bookmarks bookmarks={entries} group={group} editing={editing} onChanged={async () => {}} />,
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
})

describe('WidgetGrid', () => {
  const widgets = [
    { id: 'a', kind: 'system_health', title: 'Health', col_span: 1 },
    { id: 'b', kind: 'bookmarks', title: 'Links', col_span: 3 },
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

  it('lays the widgets out by their width', () => {
    const html = grid(false)

    expect(html).toContain('xl:col-span-3')
    expect(html).toContain('<p>system_health</p>')
    expect(html).not.toContain('Move Health')
    expect(html).toContain('href="/embeds?new=bookmarks"')
    expect(html).toContain('aria-label="Share or embed Links"')
  })

  it('can be arranged with buttons alone', () => {
    const html = grid(true)

    expect(html).toContain('aria-label="Move Health left" aria-disabled="true"')
    expect(html).toContain('aria-label="Move Health right" aria-disabled="false"')
    expect(html).toContain('aria-label="3 columns" aria-pressed="true"')
    expect(html).toContain('draggable="true"')
  })
})
