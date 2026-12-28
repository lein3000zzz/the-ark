import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'

import type { EmbedView } from '~/api/client'

import { EmbedCard, EmbedMissing } from './embed-card'

const base: EmbedView = {
  kind: 'system_health',
  title: 'Mine',
  status: 'ok',
  updated_at: '2026-01-02T03:04:05Z',
  allowed_origins: [],
}

const render = (view: Partial<EmbedView>) =>
  renderToStaticMarkup(<EmbedCard view={{ ...base, ...view }} />)

const line = { times: [60, 120], values: [1, 2] }

describe('EmbedCard', () => {
  it('shows the health', () => {
    const html = render({ system_health: { database: 'up' } })

    expect(html).toContain('Mine')
    expect(html).toContain('Database')
    expect(html).toContain('03:04:05 UTC')
  })

  it('shows a cluster, and its nodes only if they are there', () => {
    const cluster = {
      nodes_online: 3,
      nodes_total: 4,
      vms_running: 7,
      vms_total: 9,
      lxcs_running: 4,
      lxcs_total: 5,
      cpu_pct: 34.4,
      mem_pct: null,
      disk_pct: 80,
      times: line.times,
      cpu: line.values,
      mem: [null, null],
    }
    const html = render({ kind: 'proxmox_overview', status: 'degraded', proxmox: cluster })

    expect(html).toContain('3 / 4')
    expect(html).toContain('34%')
    expect(html).toContain('lein-bar')
    expect(html).toContain('CPU in the last hour')
    expect(html).not.toContain('>Memory<')

    const nodes = [
      { name: 'pve1', online: true, cpu_pct: 10, mem_pct: 20, disk_pct: 30 },
      { name: 'pve2', online: false, cpu_pct: null, mem_pct: null, disk_pct: null },
    ]
    const named = render({ kind: 'proxmox_overview', proxmox: { ...cluster, nodes } })

    expect(named).toContain('pve1')
    expect(named).toContain('CPU of pve1')
    expect(named).toContain('Offline')
  })

  it('shows a tailnet', () => {
    const tailscale = {
      devices_online: 12,
      devices_total: 14,
      exit_nodes_online: 2,
      key_health: 'warning' as const,
      times: line.times,
      online: line.values,
    }

    expect(render({ kind: 'tailscale_overview', tailscale })).toContain('12 / 14')
    expect(render({ kind: 'tailscale_overview', tailscale })).toContain('Expired or about to')
  })

  it('shows alerts', () => {
    const grafana_alerts = { firing: 2, pending: 1, ok: null, names: ['Disk full'] }
    const html = render({ kind: 'grafana_alerts', grafana_alerts })

    expect(html).toContain('Disk full')
    expect(html).toContain('–')
    expect(
      render({ kind: 'grafana_alerts', grafana_alerts: { ...grafana_alerts, names: undefined } }),
    ).not.toContain('Alerts that fire')
  })

  it('shows a metric', () => {
    const html = render({
      kind: 'grafana_metric',
      grafana_metric: {
        title: 'Load',
        unit: '%',
        value: 42.5,
        timestamps: line.times,
        values: line.values,
      },
    })

    expect(html).toContain('42.5%')
    expect(html).toContain('Load, times in UTC')
  })

  it('shows quotas', () => {
    const html = render({
      kind: 'cliproxy_overview',
      cliproxy: {
        in_flight: 3,
        accounts_healthy: 4,
        accounts_total: 5,
        quota_remaining_pct: 8,
        quotas: [
          { provider: 'alpha', remaining_pct: 8, resets_at: '2026-01-02T05:04:05Z' },
          { provider: 'beta', remaining_pct: 91.3, resets_at: null },
        ],
      },
    })

    expect(html).toContain('4 / 5')
    expect(html).toContain('8% left')
    expect(html).toContain('resets in 2 h 0 min')
    expect(html).toContain('text-destructive')
  })

  it('shows bookmarks, with links only where there are any that are safe', () => {
    const item = {
      title: 'Films',
      status: 'ok' as const,
      latency_ms: 23,
      availability_pct: 99.9,
      times: line.times,
      latencies: line.values,
    }
    const items = [
      item,
      { ...item, title: 'Linked', url: 'https://films.example' },
      { ...item, title: 'Odd', url: 'javascript:alert(1)' },
    ]
    const html = render({ kind: 'bookmarks', bookmarks: { items, total: 5, up: 3, checked: 3 } })

    expect(html).toContain('3 of 3 up')
    expect(html).toContain('99.9%')
    expect(html).toContain('And 2 more')
    expect(html.match(/<a /g)).toHaveLength(1)
    expect(html).toContain('href="https://films.example/"')
    expect(html).not.toContain('javascript:')
  })

  it('says when nothing is known', () => {
    expect(render({ status: 'unknown', updated_at: null })).toContain('Nothing is known yet')
    expect(render({ status: 'error' })).toContain('no answer')
  })

  it('does not go on saying that all is well when nothing answers', () => {
    const view = { ...base, system_health: { database: 'up' as const } }

    expect(renderToStaticMarkup(<EmbedCard view={view} />)).toContain('>Up<')

    const html = renderToStaticMarkup(<EmbedCard view={view} lost />)

    expect(html).toContain('does not answer')
    expect(html).toContain('Unknown')
  })

  it('escapes what it shows', () => {
    expect(render({ title: '<script>alert(1)</script>' })).not.toContain('<script')
  })
})

describe('EmbedMissing', () => {
  it('does not say whether there ever was an embed', () => {
    const html = renderToStaticMarkup(<EmbedMissing gone />)

    expect(html).toContain('no widget at this address')
    expect(html).not.toContain('<a ')
    expect(renderToStaticMarkup(<EmbedMissing gone={false} />)).toContain('No answer')
  })
})
