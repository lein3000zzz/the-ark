import { describe, expect, it } from 'vitest'

import type { BookmarkBody, EmbedBody, WidgetBody } from '~/api/client'

import { parseEmbedOptions, type EmbedOptions } from './embed'
import {
  badgeAddress,
  describeOrigins,
  describeSource,
  draftOf,
  EMBED_KINDS,
  embedAddress,
  EMBEDS,
  isLoaded,
  parseOrigins,
  settingsOf,
  sharePath,
  snippetsOf,
  staleEmbedsParts,
} from './embeds'
import { connectorOf } from './render.fixture'

const token = 'a'.repeat(32)
const usual: EmbedOptions = { theme: 'system', palette: 'stark', accent: null, transparent: false }
const chosen: EmbedOptions = { theme: 'light', palette: 'soft', accent: 30, transparent: true }

const embedOf = (more: Partial<EmbedBody> = {}): EmbedBody => ({
  id: 'e1',
  token,
  title: 'Cluster',
  kind: 'proxmox_overview',
  source_id: 'c1',
  config: {},
  allowed_origins: [],
  enabled: true,
  created_at: '2026-01-01T00:00:00Z',
  updated_at: '2026-01-01T00:00:00Z',
  ...more,
})

const metric = (query_id: string) =>
  embedOf({ kind: 'grafana_metric', source_id: 'g1', config: { query_id } })

const widgetOf = (kind: WidgetBody['kind'], config: WidgetBody['config'] = {}): WidgetBody => ({
  id: 'w1',
  kind,
  title: 'Widget',
  config,
  board_id: 'default',
  grid_x: 0,
  grid_y: 0,
  grid_w: 3,
  grid_h: 4,
  position: 0,
  col_span: 1,
  created_at: '',
  updated_at: '',
})

describe('addresses', () => {
  it('leave out what is usual', () => {
    expect(embedAddress('https://ark.example', token, usual)).toBe(
      `https://ark.example/embed/${token}`,
    )
    expect(badgeAddress('', token, { ...usual, theme: 'dark' })).toBe(`/badge/${token}.svg`)
    expect(badgeAddress('', token, usual)).toBe(`/badge/${token}.svg?theme=auto`)
    expect(badgeAddress('', token, chosen)).toBe(`/badge/${token}.svg?theme=light&style=soft`)
  })

  it.each([usual, chosen, { ...usual, accent: 0, theme: 'dark' as const }])(
    'are read as they were written: %j',
    (look) => {
      const { searchParams } = new URL(embedAddress('https://ark.example', token, look))

      expect(parseEmbedOptions(searchParams)).toEqual(look)
    },
  )
})

describe('snippetsOf', () => {
  it('has every way to show an embed', () => {
    const { iframe, page, markdown, image } = snippetsOf(embedOf(), 'https://ark.example', chosen)

    expect(page).toBe(
      `https://ark.example/embed/${token}?theme=light&palette=soft&accent=30&bg=transparent`,
    )
    expect(iframe).toContain(`src="${page.replaceAll('&', '&amp;')}"`)
    expect(iframe).toContain('title="Cluster"')
    expect(markdown).toBe(
      `![Cluster](https://ark.example/badge/${token}.svg?theme=light&style=soft)`,
    )
    expect(image).toContain(
      `src="https://ark.example/badge/${token}.svg?theme=light&amp;style=soft"`,
    )
  })

  it('does not let a title out of its place', () => {
    const title = '"><script>alert(1)</script> [x](https://evil.example)'
    const { iframe, markdown, image } = snippetsOf(embedOf({ title }), '', usual)

    for (const html of [iframe, image]) {
      expect(html).not.toContain('<script')
      expect(html).toContain('&quot;&gt;&lt;script&gt;')
    }

    expect(markdown).toContain(String.raw`\[x\](https`)
  })
})

describe('parseOrigins', () => {
  it('takes one on each line, and forgives the slash at the end', () => {
    expect(
      parseOrigins(' https://a.example/\n\nhttp://b.example:8080, https://c.example '),
    ).toEqual(['https://a.example', 'http://b.example:8080', 'https://c.example'])
    expect(parseOrigins(' \n ')).toEqual([])
  })

  it('leaves what is wrong for the API to refuse', () => {
    expect(parseOrigins('https://a.example/path')).toEqual(['https://a.example/path'])
    expect(parseOrigins('*')).toEqual(['*'])
  })
})

describe('describeOrigins', () => {
  it('sums them up', () => {
    expect(describeOrigins([])).toBe('Any site may show it')
    expect(describeOrigins(['https://a.example'])).toBe('Only on https://a.example')
    expect(describeOrigins(['https://a.example', 'x', 'y'])).toBe(
      'Only on https://a.example and 2 more',
    )
  })
})

describe('describeSource', () => {
  const grafana = connectorOf({
    id: 'g1',
    kind: 'grafana',
    name: 'Charts',
    config: { queries: [{ id: 'cpu', title: 'CPU' }] },
  })
  const data = {
    embeds: null,
    bookmarks: [{ id: 'b1', title: 'Films' } as BookmarkBody],
    connectors: [connectorOf(), grafana],
  }
  it('names what an embed is about', () => {
    expect(describeSource(embedOf(), data)).toBe('Home')
    expect(describeSource(embedOf({ kind: 'bookmark_status', source_id: 'b1' }), data)).toBe(
      'Films',
    )
    expect(describeSource(embedOf({ kind: 'system_health', source_id: null }), data)).toBe('')
    expect(describeSource(metric('cpu'), data)).toBe('Charts, CPU')
  })

  it('does not take what was not loaded for gone', () => {
    expect(describeSource(embedOf(), { ...data, connectors: null })).toBe('')
    expect(isLoaded('proxmox_overview', { ...data, connectors: null })).toBe(false)
    expect(isLoaded('bookmark_status', { ...data, connectors: null })).toBe(true)
    expect(isLoaded('system_health', { embeds: null, bookmarks: null, connectors: null })).toBe(
      true,
    )
  })

  it('says when that is gone', () => {
    expect(describeSource(embedOf({ source_id: 'x' }), data)).toBeNull()
    expect(describeSource(embedOf({ source_id: 'g1' }), data)).toBeNull()
    expect(describeSource(metric('memory'), data)).toBeNull()
  })
})

describe('draftOf', () => {
  it('reads what a widget asks for', () => {
    const path = sharePath(widgetOf('proxmox_overview'), [
      connectorOf({ id: 'g1', kind: 'grafana' }),
      connectorOf({ id: 'p1' }),
    ])

    expect(path).toBe('/embeds?new=proxmox_overview&source=p1')
    expect(draftOf(new URLSearchParams(path!.split('?')[1]))).toEqual({
      kind: 'proxmox_overview',
      source: 'p1',
      group: '',
    })
  })

  it('is about the connector that the widget is about', () => {
    const both = [connectorOf({ id: 'p1' }), connectorOf({ id: 'p2' })]
    const source = (config: WidgetBody['config']) =>
      sharePath(widgetOf('proxmox_overview', config), both)

    expect(source({ connector_id: 'p2' })).toBe('/embeds?new=proxmox_overview&source=p2')
    expect(source({ connector_id: 'gone' })).toBe('/embeds?new=proxmox_overview&source=p1')
  })

  it('takes the group of the bookmarks along', () => {
    expect(sharePath(widgetOf('bookmarks', { group: 'Films & TV' }), [])).toBe(
      '/embeds?new=bookmarks&group=Films+%26+TV',
    )
    expect(sharePath(widgetOf('system_health'), [connectorOf()])).toBe('/embeds?new=system_health')
    expect(sharePath(widgetOf('connector_summary'), [])).toBeNull()
  })

  it.each(['', 'new=clock', 'new=constructor', 'new='])('ignores %j', (query) => {
    expect(draftOf(new URLSearchParams(query))).toBeNull()
  })
})

describe('embeds', () => {
  it('say of every kind what stays hidden', () => {
    expect(EMBED_KINDS).toHaveLength(8)

    for (const kind of EMBED_KINDS) {
      expect(EMBEDS[kind].hidden).not.toBe('')
    }
  })

  it('are stored as they are', () => {
    expect(settingsOf(embedOf())).toEqual({
      title: 'Cluster',
      source_id: 'c1',
      config: {},
      allowed_origins: [],
      enabled: true,
    })
    expect(settingsOf(embedOf({ source_id: null }))).not.toHaveProperty('source_id')
  })

  it('are loaded again when they were changed', () => {
    const change = { name: 'embed.changed', data: { action: 'updated' } } as const

    expect(staleEmbedsParts(change)).toEqual(['embeds'])
    expect(staleEmbedsParts({ name: 'resync', data: {} })).toHaveLength(3)
    expect(staleEmbedsParts({ ...change, name: 'widget.changed' })).toEqual([])
  })
})
