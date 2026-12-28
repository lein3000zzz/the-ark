import { readFileSync } from 'node:fs'

import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'

import type { UIBlock } from '~/api/client'
import { renderPage } from '~/lib/render.fixture'

import { BlockRenderer } from './block-renderer'

const render = (blocks: UIBlock[], onAction?: () => void) =>
  renderPage(<BlockRenderer blocks={blocks} onAction={onAction} />)

const evil = '<img src=x onerror=alert(1)>'
const escaped = '&lt;img src=x onerror=alert(1)&gt;'

describe('BlockRenderer', () => {
  it('shows numbers, and which of them someone should look at', () => {
    const block: UIBlock = {
      type: 'stat_cards',
      title: 'Machines',
      stats: [
        { label: 'Up', value: '3 / 4', hint: 'one is off' },
        { label: 'Load', value: '9', tone: 'error' },
      ],
    }
    const html = render([block])

    expect(html).toContain('aria-label="Machines"')
    expect(html).toContain('3 / 4')
    expect(html).toContain('one is off')
    expect(html.match(/text-destructive/g)).toHaveLength(1)

    const small = renderPage(<BlockRenderer blocks={[block]} compact />)

    expect(small).toContain('3 / 4')
    expect(small).not.toContain('lein-box')
  })

  it('shows meters, also for what nobody knows', () => {
    const html = render([
      {
        type: 'meters',
        meters: [
          { label: 'Memory', pct: 91, text: '9 of 10 GiB', tone: 'degraded' },
          { label: 'Disk', pct: null },
        ],
      },
    ])

    expect(html).toContain('value="91"')
    expect(html).toContain('9 of 10 GiB')
    expect(html).toContain('Disk')
    expect(html.match(/<progress/g)).toHaveLength(1)
  })

  it('shows a table with links', () => {
    const html = render([
      {
        type: 'table',
        title: 'Hosts',
        table: {
          columns: [{ label: 'Host' }, { label: 'Delay', align: 'end' }],
          rows: [
            [{ text: 'web', url: '/plugins/acme?q=web' }, { text: '5 ms' }],
            [
              { text: 'db', url: 'https://db.example.com' },
              { text: '–', tone: 'error' },
            ],
          ],
        },
      },
    ])

    expect(html).toContain('<th scope="col">Host</th>')
    expect(html).toContain('<th scope="col" class="lein-table-number">Delay</th>')
    expect(html).toContain('href="/plugins/acme?q=web"')
    expect(html).toContain('href="https://db.example.com/"')
    expect(html).toContain('rel="noopener noreferrer"')
    expect(html).toContain('lein-table-number text-destructive')

    const empty = { columns: [{ label: 'Host' }], rows: [], empty: 'No hosts.' }

    expect(render([{ type: 'table', table: empty }])).toContain('No hosts.')
  })

  it('draws a chart for every line', () => {
    const html = render([
      {
        type: 'chart',
        chart: {
          unit: '%',
          times: [60, 120],
          series: [
            { label: 'web', values: [1, null] },
            { label: 'db', values: [2, 3] },
          ],
        },
      },
    ])

    expect(html).toContain('web, times in UTC')
    expect(html).toContain('db, times in UTC')
    expect(render([{ type: 'chart', chart: { times: [], series: [] } }])).toContain(
      'nothing to draw',
    )
  })

  it('shows notices, facts and Markdown', () => {
    const html = render([
      { type: 'notice', notice: { text: 'All is well' } },
      { type: 'notice', notice: { text: 'It burns', tone: 'error' } },
      { type: 'facts', facts: [{ label: 'Version', value: '1.2', url: 'https://example.com' }] },
      { type: 'markdown', markdown: '# Notes\n\n- **one**\n- [two](https://example.com/two)' },
    ])

    expect(html.match(/role="alert"/g)).toHaveLength(1)
    expect(html).toContain('<dt>Version</dt>')
    expect(html).toContain('<strong class="font-medium">one</strong>')
    expect(html).toContain('href="https://example.com/two"')
  })

  it('shows one tab, with whatever is in it', () => {
    const html = render([
      {
        type: 'tabs',
        title: 'Zones',
        tabs: [
          { label: 'North', blocks: [{ type: 'notice', notice: { text: 'In the north' } }] },
          { label: 'South', blocks: [{ type: 'notice', notice: { text: 'In the south' } }] },
        ],
      },
      { type: 'tabs', tabs: [{ label: 'Alone', blocks: [] }] },
    ])
    const ids = [...html.matchAll(/ id="([^"]+)"/g)].map(([, id]) => id)

    expect(html).toContain('aria-selected="true"')
    expect(html).toContain('In the north')
    expect(html).not.toContain('In the south')
    expect(new Set(ids).size).toBe(ids.length)
  })

  it('has buttons only where something can be done with them', () => {
    const blocks: UIBlock[] = [
      { type: 'actions', actions: [{ action: 'restart', label: 'Restart' }] },
    ]

    expect(render(blocks)).not.toContain('<button')
    expect(render(blocks, () => {})).toContain('Restart</button>')
  })

  it('leaves out what it does not know, and what is empty', () => {
    const odd = [
      { type: 'iframe', markdown: 'x' },
      { type: 'stat_cards' },
      { type: 'table' },
      { type: 'notice', markdown: 'in the wrong place' },
      { type: 'tabs', tabs: [] },
      { type: 'markdown', title: 'Nothing below' },
    ] as unknown as UIBlock[]

    expect(renderToStaticMarkup(<BlockRenderer blocks={odd} />)).toMatch(/^<div[^>]*><\/div>$/)
  })
})

describe('what a plugin says', () => {
  const everywhere: UIBlock[] = [
    { type: 'stat_cards', title: evil, stats: [{ label: evil, value: evil, hint: evil }] },
    { type: 'meters', meters: [{ label: evil, pct: 5, text: evil }] },
    {
      type: 'table',
      title: evil,
      table: { columns: [{ label: evil }], rows: [[{ text: evil }]] },
    },
    {
      type: 'chart',
      chart: { unit: evil, times: [1, 2], series: [{ label: evil, values: [1, 2] }] },
    },
    { type: 'notice', notice: { text: evil } },
    { type: 'facts', facts: [{ label: evil, value: evil }] },
    { type: 'actions', actions: [{ action: 'x', label: evil }] },
    { type: 'tabs', tabs: [{ label: evil, blocks: [{ type: 'markdown', markdown: evil }] }] },
    { type: 'markdown', markdown: `${evil}\n\n<script>alert(1)</script>` },
  ]

  it.each(everywhere)('is text and never markup: $type', (block) => {
    const html = render([block], () => {})

    expect(html).toContain(escaped)
    expect(html).not.toContain('<img')
    expect(html).not.toContain('<script')
  })

  it.each([
    'javascript:alert(1)',
    ' javascript:alert(1)',
    'JaVaScRiPt:alert(1)',
    'data:text/html,<script>alert(1)</script>',
    'vbscript:x',
    'file:///etc/passwd',
    '//evil.example',
    '/\\evil.example',
  ])('does not lead to %s', (url) => {
    const html = render([
      { type: 'facts', facts: [{ label: 'a', value: 'there', url }] },
      { type: 'table', table: { columns: [{ label: 'a' }], rows: [[{ text: 'there', url }]] } },
      { type: 'markdown', markdown: `[there](${url})` },
    ])

    expect(html).toContain('there')
    expect(html).not.toContain('<a ')
  })

  it('never becomes markup by another way', () => {
    for (const file of ['block-renderer', 'plugin-view', 'schema-form', 'action-dialog']) {
      const source = readFileSync(new URL(`${file}.tsx`, import.meta.url), 'utf8')

      expect(source).not.toMatch(
        /dangerouslySetInnerHTML|innerHTML|eval\(|new Function|<iframe|<script/,
      )
    }
  })
})
