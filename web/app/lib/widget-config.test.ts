import { describe, expect, it } from 'vitest'

import type { WidgetBody } from '~/api/client'

import {
  configOf,
  displayControls,
  displayOf,
  neededParts,
  pinOf,
  withDensity,
  withPin,
  withSetting,
  type Density,
  type Display,
} from './widget-config'
import { WIDGET_KINDS, type WidgetKind } from './widgets'

const DENSITIES: Density[] = ['compact', 'standard', 'detailed']

/** What is read of a config after it was saved as it was shown. */
const saved = (kind: WidgetKind, display: Display, config = {}) => configOf(kind, config, display)

describe('displayOf', () => {
  it('takes an empty config, or none, for the standard', () => {
    for (const kind of WIDGET_KINDS) {
      expect(displayOf(kind, {})).toEqual(displayOf(kind))
      expect(displayOf(kind, {}).density).toBe('standard')
      expect(saved(kind, displayOf(kind, {}))).toEqual({})
    }

    expect(displayOf('proxmox_overview', {}).settings).toEqual({
      show_meters: true,
      show_stats: true,
      show_nodes: false,
      show_guests: false,
      guest_filter: 'running',
      max_items: 5,
      show_storage: false,
    })
    expect(displayOf('bookmarks', { group: 'Media' }).settings).toMatchObject({
      layout: 'cards',
      show_sparklines: true,
      show_descriptions: true,
      show_latency: true,
      show_uptime: false,
      show_tls: false,
    })
  })

  it('goes by the density, and by what was changed after that', () => {
    expect(
      displayOf('cliproxy_overview', { density: 'detailed', show_models: false, max_items: 20 })
        .settings,
    ).toEqual({
      quota_mode: 'all',
      show_balances: true,
      show_stats: true,
      show_accounts: true,
      max_items: 20,
      show_models: false,
    })
    expect(displayOf('tailscale_overview', { show_devices: true }).settings).toMatchObject({
      show_devices: true,
      show_meter: true,
    })
  })

  it.each([
    { density: 'huge' },
    { density: null },
    { density: 'constructor' },
    { show_stats: 'yes', show_meter: 1, show_devices: null },
    { max_items: 7, device_filter: 'offline' },
    { max_items: '10' },
    { unknown: true },
  ])('does not mind %j', (config) => {
    expect(displayOf('tailscale_overview', config)).toEqual(displayOf('tailscale_overview'))
  })

  it('takes no more alerts than the list can have', () => {
    expect(displayOf('grafana_alerts', { max_items: 20 }).settings.max_items).toBe(5)
    expect(displayOf('grafana_alerts', { max_items: 10 }).settings.max_items).toBe(10)
  })
})

describe('the presets', () => {
  it('show more from one to the next', () => {
    for (const kind of WIDGET_KINDS) {
      const [compact, standard, detailed] = DENSITIES.map(
        (density) =>
          Object.values(displayOf(kind, { density }).settings).filter((value) => value === true)
            .length,
      )

      expect(compact).toBeLessThanOrEqual(standard!)
      expect(standard).toBeLessThanOrEqual(detailed!)
    }
  })

  it('take back what was changed by hand', () => {
    const changed = withSetting(
      'proxmox_overview',
      displayOf('proxmox_overview'),
      'show_nodes',
      true,
    )

    expect(withDensity('proxmox_overview', changed, 'standard')).toEqual(
      displayOf('proxmox_overview'),
    )
    expect(withDensity('proxmox_overview', changed, 'compact')).toEqual(
      displayOf('proxmox_overview', { density: 'compact' }),
    )
  })

  it('leave the status board a status board', () => {
    const board = displayOf('bookmarks', { layout: 'status' })

    expect(board.settings).toMatchObject({ show_uptime: true, show_tls: true })
    expect(withDensity('bookmarks', board, 'compact').settings).toMatchObject({
      layout: 'status',
      show_uptime: true,
      show_latency: false,
    })
  })
})

describe('withSetting', () => {
  it('brings what comes with another layout, and keeps what was changed', () => {
    const cards = withSetting('bookmarks', displayOf('bookmarks'), 'show_latency', false)
    const board = withSetting('bookmarks', cards, 'layout', 'status')

    expect(board.settings).toEqual({
      layout: 'status',
      show_uptime: true,
      show_tls: true,
      show_latency: false,
      show_sparklines: true,
      show_descriptions: false,
    })
    expect(withSetting('bookmarks', board, 'layout', 'cards')).toEqual(cards)
  })
})

describe('configOf', () => {
  it('stores only what is not usual, and reads the same again', () => {
    const start = displayOf('proxmox_overview')
    const detailed = withDensity('proxmox_overview', start, 'detailed')
    const chosen = withSetting('proxmox_overview', detailed, 'show_storage', false)

    expect(saved('proxmox_overview', chosen)).toEqual({ density: 'detailed', show_storage: false })
    expect(displayOf('proxmox_overview', saved('proxmox_overview', chosen))).toEqual(chosen)
    expect(
      saved('proxmox_overview', withSetting('proxmox_overview', chosen, 'show_storage', true)),
    ).toEqual({ density: 'detailed' })
  })

  it('reads the same again whatever is chosen', () => {
    for (const kind of WIDGET_KINDS) {
      for (const layout of ['cards', 'status']) {
        for (const density of DENSITIES) {
          const start = displayOf(kind, { density, ...(kind === 'bookmarks' && { layout }) })

          for (const control of displayControls(kind, start)) {
            const values =
              control.type === 'switch' ? [true, false] : control.options.map(({ value }) => value)

            for (const value of values) {
              const changed = withSetting(kind, start, control.name, value)

              expect(displayOf(kind, saved(kind, changed))).toEqual(changed)
            }
          }
        }
      }
    }
  })

  it('keeps what is not about the look', () => {
    const config = { group: 'Projects', later: [1], connector_id: 'c1', density: 'compact' }

    expect(configOf('bookmarks', config, displayOf('bookmarks', { layout: 'status' }))).toEqual({
      group: 'Projects',
      later: [1],
      connector_id: 'c1',
      layout: 'status',
    })
  })
})

const names = (kind: WidgetKind, config = {}) =>
  displayControls(kind, displayOf(kind, config)).map(({ name }) => name)

describe('displayControls', () => {
  it('asks which and how many only of what is shown', () => {
    expect(names('tailscale_overview')).toEqual(['show_meter', 'show_stats', 'show_devices'])
    expect(names('tailscale_overview', { show_devices: true })).toEqual([
      'show_meter',
      'show_stats',
      'show_devices',
      'device_filter',
      'max_items',
    ])
    expect(names('connector_summary')).toEqual([])
  })

  it('offers everything that a widget can show', () => {
    for (const kind of WIDGET_KINDS) {
      expect(names(kind, { density: 'detailed' }).toSorted()).toEqual(
        Object.keys(displayOf(kind).settings).toSorted(),
      )
    }
  })
})

describe('a pin', () => {
  it('is the ID of a connector', () => {
    expect(pinOf({ connector_id: 'c1' })).toBe('c1')
    expect(pinOf({ connector_id: '' })).toBeUndefined()
    expect(pinOf({ connector_id: 7 })).toBeUndefined()
    expect(pinOf(undefined)).toBeUndefined()
    expect(withPin({ density: 'compact' }, 'c1')).toEqual({
      density: 'compact',
      connector_id: 'c1',
    })
    expect(withPin({ density: 'compact', connector_id: 'c1' }, '')).toEqual({ density: 'compact' })
  })
})

const widget = (kind: WidgetKind, config = {}) => ({ kind, config }) as WidgetBody

const partsOf = (kind: WidgetKind, connector: 'grafana' | 'cliproxy' | 'tailscale') =>
  neededParts([widget(kind, { density: 'detailed' })], { id: 'x', kind: connector })

describe('neededParts', () => {
  const cluster = { id: 'p1', kind: 'proxmox' } as const

  it('are the summary alone, unless a widget shows more', () => {
    expect(neededParts(null, cluster)).toEqual(['summary'])
    expect(
      neededParts(
        WIDGET_KINDS.map((kind) => widget(kind)),
        cluster,
      ),
    ).toEqual(['summary'])
    expect(neededParts([widget('tailscale_overview', { density: 'detailed' })], cluster)).toEqual([
      'summary',
    ])
  })

  it('are what all the widgets about a connector show', () => {
    const widgets = [
      widget('proxmox_overview', { show_nodes: true, connector_id: 'p1' }),
      widget('proxmox_overview', { show_guests: true, connector_id: 'p2' }),
      widget('proxmox_overview', { show_storage: true, show_nodes: true }),
    ]

    expect(neededParts(widgets, cluster)).toEqual(['summary', 'nodes', 'storage'])
    expect(neededParts(widgets, { ...cluster, id: 'p2' })).toEqual([
      'summary',
      'guests',
      'nodes',
      'storage',
    ])
  })

  it('have a name for everything that is shown in detail', () => {
    expect(partsOf('grafana_alerts', 'grafana')).toEqual([
      'summary',
      'alerts',
      'queries',
      'dashboards',
    ])
    expect(partsOf('cliproxy_overview', 'cliproxy')).toEqual([
      'summary',
      'in_flight',
      'quotas',
      'accounts',
      'models',
    ])
    expect(partsOf('tailscale_overview', 'tailscale')).toEqual(['summary', 'devices'])
  })
})
