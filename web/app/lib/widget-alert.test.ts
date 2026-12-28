import { describe, expect, it } from 'vitest'

import type { WidgetBody } from '~/api/client'

import { pluginOf } from './plugins.fixture'
import { alertOfWidget } from './widget-alert'

const about = (kind: string, config: WidgetBody['config'] = {}, plugins = [pluginOf()]) =>
  alertOfWidget({ id: 'w', kind, title: 'Mine', config } as WidgetBody, plugins)

describe('alertOfWidget', () => {
  it.each([
    ['proxmox_overview', 'proxmox', 'node.mem_pct'],
    ['tailscale_overview', 'tailscale', 'device.key_expiry'],
    ['grafana_alerts', 'grafana', 'alerts.firing'],
    ['cliproxy_overview', 'cliproxy', 'quota.remaining_pct'],
  ])('is about every connector of the kind of %s, with its signal', (kind, connector, signal) => {
    expect(about(kind)).toEqual({
      name: 'Mine',
      prefill: { source_kind: 'connector', connector_kind: connector, signal },
    })
  })

  it('is about the connector that the widget is pinned to', () => {
    expect(about('tailscale_overview', { connector_id: 'c1' })?.prefill.source_id).toBe('c1')
  })

  it('is about the storage if that is what the widget shows', () => {
    const storage = about('proxmox_overview', { show_storage: true, show_nodes: false })
    const both = about('proxmox_overview', { show_storage: true, show_nodes: true })

    expect(storage?.prefill.signal).toBe('storage.used_pct')
    expect(both?.prefill.signal).toBe('node.mem_pct')
  })

  it('is about all there are for the lists of bookmarks and connectors', () => {
    expect(about('bookmarks', { group: 'Media' })).toEqual({
      name: 'all bookmarks',
      prefill: { source_kind: 'bookmark' },
    })
    expect(about('connector_summary')?.prefill).toEqual({ source_kind: 'connector' })
  })

  it('knows the widgets of any plugin that has connectors', () => {
    expect(about('acme_machines')?.prefill).toEqual({
      source_kind: 'connector',
      connector_kind: 'acme',
    })

    const [spec] = pluginOf().widget_specs
    const alone = pluginOf({ widget_specs: [{ ...spec!, requires_connector: false }] })

    expect(about('acme_machines', {}, [alone])).toBeNull()
  })

  it('is nothing for a widget with nothing to watch', () => {
    expect(about('system_health')).toBeNull()
    expect(about('unheard_of')).toBeNull()
  })
})
