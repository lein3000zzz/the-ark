import type { ReactNode } from 'react'
import { describe, expect, it } from 'vitest'

import type { EmbedView, PluginList, WidgetBody } from '~/api/client'
import { EmbedCard } from '~/components/embeds/embed-card'
import { Orphans } from '~/components/plugins/orphans'
import { isOff } from '~/components/plugins/plugin-actions'
import { needsQuestion } from '~/components/plugins/action-dialog'
import { PROXMOX_FORM } from '~/components/proxmox/proxmox-form'
import { PluginWidget } from '~/components/widgets/plugin-widget'
import { ProxmoxOverview } from '~/components/widgets/proxmox-overview'

import { connectorPath } from './connector-page'
import { describeSource, draftOf, embedChoices, embedInfo, EMBEDS, sharePath } from './embeds'
import { formOf, OWN_UI, ownEmbed, ownUI, ownWidget } from './plugin-registry'
import { navEntries, OWN_PAGES, pagePath } from './plugins'
import { PluginsContext } from './plugins-context'
import { pluginList, pluginOf } from './plugins.fixture'
import { connectorOf, renderPage, snapshotOf } from './render.fixture'
import { WIDGET_KINDS, widgetChoices } from './widgets'

const acme = connectorOf({ id: 'a1', kind: 'acme', name: 'Factory' })
const widget = (kind: string, config = {}): WidgetBody => ({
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
const within = (list: PluginList | null, element: ReactNode) =>
  renderPage(<PluginsContext value={list}>{element}</PluginsContext>)

describe('the plugins that this app knows', () => {
  it('keep pages, forms, widgets and embeds of their own', () => {
    expect(Object.keys(OWN_UI)).toEqual(OWN_PAGES)
    expect(OWN_PAGES.map(pagePath)).toEqual(['/proxmox', '/tailscale', '/grafana', '/cliproxy'])

    for (const [id, { page, form, widgets, embeds }] of Object.entries(OWN_UI)) {
      expect(page).toBe(`/${id}`)
      expect(form.kind).toBe(id)
      expect(Object.keys(widgets)).not.toHaveLength(0)
      expect(embeds.map(ownEmbed)).not.toContain(undefined)
    }

    expect(ownWidget('proxmox_overview')).toBe(ProxmoxOverview)
    expect(formOf(pluginOf({ id: 'proxmox' }))).toBe(PROXMOX_FORM)
  })

  it('cover every widget and embed that needs one', () => {
    const connected = Object.entries(EMBEDS).filter(
      ([, { source }]) => source && source !== 'bookmark',
    )

    expect(connected.map(([kind]) => ownEmbed(kind))).not.toContain(undefined)
    expect(WIDGET_KINDS.filter((kind) => ownWidget(kind))).toHaveLength(4)
  })
})

describe('a plugin that this app does not know', () => {
  it.each(['acme', 'constructor', 'toString', '__proto__'])('falls back for %s', (id) => {
    expect(ownUI(id)).toBeUndefined()
    expect(ownWidget(id)).toBeUndefined()
    expect(ownEmbed(id)).toBeUndefined()
    expect(formOf(pluginOf({ id })).kind).toBe(id)
    expect(pagePath(id)).toBe(`/plugins/${id}`)
  })

  it('has a page that connectors and the navigation lead to', () => {
    expect(connectorPath('acme', 'a1')).toBe('/plugins/acme?connector=a1')
    expect(connectorPath('proxmox', 'p1')).toBe('/proxmox?connector=p1')
    expect(navEntries(pluginList()).map(({ path }) => path)).toEqual([
      '/proxmox',
      '/tailscale',
      '/plugins/acme',
      '/embeds',
    ])
    expect(navEntries(pluginList())[2]).toMatchObject({ title: 'Acme', icon: 'cpu' })
  })

  it('is in the navigation only if it wants to be', () => {
    const list = pluginList()

    list.plugins = [pluginOf({ nav_item: undefined })]
    expect(navEntries(list).map(({ path }) => path)).toEqual(['/embeds'])
  })

  it('brings widgets to choose from', () => {
    const choices = widgetChoices(pluginList())

    expect(choices.map(({ kind }) => kind)).toEqual([
      'system_health',
      'tailscale_overview',
      'proxmox_overview',
      'acme_machines',
    ])
    expect(choices.at(-1)).toMatchObject({
      title: 'Acme machines',
      summary: 'How many run.',
    })
    expect(choices[0]!.title).toBe('System health')
  })

  it('has a widget that loads what the plugin describes', () => {
    const systems = { connectors: [acme], summaries: { a1: snapshotOf({ up: 1 }) } }
    const html = within(
      pluginList(),
      <PluginWidget widget={widget('acme_machines')} {...systems} />,
    )

    expect(html).toContain('Factory')
    expect(html).toContain('href="/plugins/acme?connector=a1"')
    expect(html).toContain('aria-label="Loading"')

    const none = within(
      pluginList(),
      <PluginWidget widget={widget('acme_machines')} connectors={[]} summaries={{}} />,
    )

    expect(none).toContain('Acme is not connected yet.')
    expect(none).toContain('href="/plugins/acme"')
  })

  it('leaves widgets of others alone', () => {
    const html = within(
      pluginList(),
      <PluginWidget widget={widget('proxmox_overview')} connectors={[]} summaries={{}} />,
    )

    expect(html).toContain('Proxmox is not connected yet.')
  })

  it('says so when it is gone', () => {
    const lost = <PluginWidget widget={widget('gone_thing')} connectors={[]} summaries={{}} />

    expect(within(pluginList(), lost)).toContain('The plugin for this widget is not there.')
    expect(within(null, lost)).toContain('could not be loaded')
  })

  it('leaves connectors that can still be deleted', () => {
    const html = renderPage(<Orphans connectors={[acme]} />)

    expect(html).toContain('Factory')
    expect(html).toContain('Delete</button>')
  })

  it('brings embeds', () => {
    const { plugins } = pluginList()
    const data = { embeds: [], bookmarks: [], connectors: [acme] }
    const embed = { kind: 'acme_status', source_id: 'a1', config: {} } as unknown as Parameters<
      typeof describeSource
    >[0]

    expect(embedInfo('acme_status')).toBeUndefined()
    expect(embedInfo('acme_status', plugins)).toMatchObject({
      title: 'Acme status',
      source: 'acme',
    })
    expect(embedChoices(plugins).at(-1)).toEqual({ kind: 'acme_status', title: 'Acme status' })
    expect(embedChoices(plugins)).toHaveLength(9)
    expect(describeSource(embed, data, plugins)).toBe('Factory')
    expect(draftOf(new URLSearchParams('new=acme_status'), plugins)?.kind).toBe('acme_status')
    expect(draftOf(new URLSearchParams('new=acme_status'))).toBeNull()
    expect(sharePath(widget('acme_machines'), [acme], plugins)).toBe(
      '/embeds?new=acme_status&source=a1',
    )
    expect(sharePath(widget('acme_machines'), [acme])).toBeNull()
  })

  it('has embeds that show its blocks or, without any, its data', () => {
    const view: EmbedView = {
      kind: 'acme_status',
      title: 'Machines',
      status: 'ok',
      updated_at: null,
      allowed_origins: [],
      plugin_data: { machines_up: 3, fine: true, nested: { secret: 1 } },
    }
    const data = renderPage(<EmbedCard view={view} />)

    expect(data).toContain('<dt>machines up</dt><dd>3</dd>')
    expect(data).toContain('<dd>Yes</dd>')
    expect(data).not.toContain('nested')

    const blocks: EmbedView['blocks'] = [
      { type: 'stat_cards', stats: [{ label: 'Up', value: '3 of 4' }] },
      { type: 'actions', actions: [{ action: 'restart', label: 'Restart' }] },
    ]
    const drawn = renderPage(<EmbedCard view={{ ...view, blocks }} />)

    expect(drawn).toContain('3 of 4')
    expect(drawn).not.toContain('machines up')
    expect(drawn).not.toContain('<button')
  })
})

describe('without a list of plugins', () => {
  it('there is what this app has of its own', () => {
    expect(navEntries(null).map(({ path }) => path)).toEqual([
      '/proxmox',
      '/tailscale',
      '/grafana',
      '/cliproxy',
      '/embeds',
    ])
    expect(widgetChoices(null).map(({ kind }) => kind)).toEqual(WIDGET_KINDS)
  })
})

describe('actions', () => {
  const [spec] = pluginOf().action_specs

  it('are off until the connector allows them', () => {
    expect(isOff(spec!, acme)).toContain('turned off')
    expect(isOff(spec!, { ...acme, config: { allow_restart: 'yes' } })).toContain('turned off')
    expect(isOff(spec!, { ...acme, config: { allow_restart: true } })).toBe('')
    expect(isOff(spec!, { ...acme, enabled: false })).toContain('paused')
  })

  it('are asked about if the plugin says so, or if they can break something', () => {
    const wish = { action: 'x', label: 'X', spec: { ...spec!, dangerous: false } }
    const harmless = { ...spec!, dangerous: false, requires_confirm: false }

    expect(needsQuestion(wish)).toBe(true)
    expect(needsQuestion({ ...wish, spec: harmless })).toBe(false)
    expect(needsQuestion({ ...wish, spec: { ...harmless, dangerous: true } })).toBe(true)
    expect(needsQuestion({ ...wish, spec: undefined, confirm: 'Sure?' })).toBe(true)
  })
})
