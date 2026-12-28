import { describe, expect, it } from 'vitest'

import { GrafanaAlerts } from '~/components/widgets/grafana-alerts'
import type { GrafanaPayload } from '~/lib/grafana'
import { connectorOf, renderPage, snapshotOf } from '~/lib/render.fixture'

import { Board } from './board'
import { GRAFANA_FORM } from './grafana-form'

const connector = connectorOf({ kind: 'grafana', name: 'Lab' })

const payload: GrafanaPayload = {
  summary: {
    version: '12.1.0',
    database: 'ok',
    alerts_total: 8,
    alerts_firing: 1,
    alerts_pending: 1,
    alerts_normal: 5,
    alerts_nodata: 0,
    alerts_error: 1,
    dashboards_count: 70,
    datasources_count: null,
    queries_total: 2,
    queries_failed: 1,
  },
  alerts: [
    {
      name: '<b>DiskFull</b>',
      state: 'firing',
      reason: 'nodata',
      labels: { host: 'nas' },
      summary: 'nas is full',
      folder: 'Homelab',
      active_since: '2026-01-02T02:04:05Z',
      silenced: false,
      rule_uid: 'r1',
      rule_url: 'https://grafana.example.com/alerting/grafana/r1/view',
      silence_url: 'javascript:alert(1)',
    },
    {
      name: 'Load',
      state: 'pending',
      reason: '',
      labels: {},
      summary: '',
      folder: '',
      active_since: null,
      silenced: true,
      rule_uid: '',
      rule_url: '',
      silence_url: '',
    },
  ],
  rule_problems: [{ name: 'Broken', health: 'error', message: 'no such table', rule_url: '' }],
  queries: [
    {
      id: 'cpu',
      title: 'CPU',
      unit: '%',
      datasource_uid: 'prom',
      error: '',
      value: 12.34,
      at: '2026-01-02T03:04:00Z',
      series: [
        { name: 'pve1', value: 12.34 },
        { name: 'pve2', value: null },
      ],
      series_total: 9,
      times: [1767322800],
      values: [12.34],
    },
    {
      id: 'bad',
      title: 'Bad',
      unit: '',
      datasource_uid: 'prom',
      error: 'parse error',
      value: null,
      at: null,
      series: [],
      series_total: 0,
      times: [],
      values: [],
    },
  ],
  dashboards: [
    {
      uid: 'd1',
      title: 'Nodes',
      folder: 'Homelab',
      tags: ['linux'],
      starred: true,
      url: 'https://grafana.example.com/d/d1',
    },
    { uid: '', title: 'Odd', folder: '', tags: [], starred: false, url: 'javascript:alert(1)' },
  ],
  datasources: [{ uid: 'prom', name: 'Prometheus', type: 'prometheus', is_default: true }],
  notes: [{ part: 'datasources', message: 'the service account may not read them' }],
}

const board = (more: Partial<GrafanaPayload> = {}, address?: string) =>
  renderPage(
    <Board connector={connector} snapshot={snapshotOf({ ...payload, ...more })} />,
    address,
  )

describe('Board', () => {
  it('shows what fires, since when, and where to look', () => {
    const html = board()

    expect(html).toContain('&lt;b&gt;DiskFull&lt;/b&gt;')
    expect(html).toContain('lein-notice-danger')
    expect(html).toContain('for 1 h 0 min')
    expect(html).toContain('nas is full')
    expect(html).toContain('host=nas')
    expect(html).toContain('No data')
    expect(html).toContain('Silenced')
    expect(html).toContain('8 rules · 5 normal · 1 with an error')
    expect(html).toContain('1 rule without a result')
    expect(html).toContain('no such table')
    expect(html).toContain('Data sources: the service account may not read them')
  })

  it('leads to Grafana in another tab, and nowhere else', () => {
    const html = board()

    expect(html).toMatch(
      /href="https:\/\/grafana\.example\.com\/d\/d1" target="_blank" rel="noopener noreferrer"/,
    )
    expect(html).toContain('href="https://grafana.example.com/alerting/grafana/r1/view"')
    expect(html).not.toContain('href="javascript')
    expect(html).toContain('Grafana has 70.')
  })

  it('shows each number with its unit, or why there is none', () => {
    const html = board()

    expect(html).toContain('12.3%')
    expect(html).toContain('parse error')
    expect(html).toContain('9 series, of which the first is drawn')
    expect(html).toContain('<option value="query.cpu">CPU</option>')
    expect(board({ queries: [] })).toContain('There are no metrics yet')
  })

  it('does not call it calm when nobody knows', () => {
    const { summary } = payload

    expect(board({ alerts: [] })).toContain('Nothing fires')
    expect(board({ alerts: [], summary: { ...summary, alerts_pending: null } })).toContain(
      'Whether something is about to is not known.',
    )
    expect(board({ dashboards: [], summary: { ...summary, dashboards_count: null } })).toContain(
      'The dashboards could not be read.',
    )
    expect(board({ alerts: [], summary: { ...summary, alerts_firing: null } })).toContain(
      'Nobody knows whether something fires.',
    )
  })

  it('marks the alert that a link leads to', () => {
    expect(board({}, '/?alert=Load').match(/aria-current/g)).toHaveLength(1)
    expect(board()).not.toContain('aria-current')
  })

  it('says so when a snapshot cannot be read', () => {
    expect(renderPage(<Board connector={connector} snapshot={snapshotOf({})} />)).toContain(
      'nothing to show yet',
    )
  })
})

const formOf = (entries: [string, string][]) => {
  const data = new FormData()

  for (const [name, value] of entries) {
    data.append(name, value)
  }

  return data
}

const row = (id: string, title: string, unit: string): [string, string][] => [
  ['query_id', id],
  ['query_title', ` ${title} `],
  ['query_datasource', 'prom'],
  ['query_expr', `up{x="${title}"}`],
  ['query_unit', unit],
  ['query_legend', ''],
]

describe('the form', () => {
  it('reads the metrics row by row', () => {
    expect(
      GRAFANA_FORM.read(
        formOf([
          ['base_url', ' https://g '],
          ['service_account_token', ''],
          ['dashboard_tag', 'home'],
          ['starred_only', 'on'],
          ...row('old-id', 'CPU', '%'),
          ...row('', 'Free memory', ''),
        ]),
      ),
    ).toEqual({
      config: {
        base_url: 'https://g',
        tls_skip_verify: false,
        starred_only: true,
        dashboard_tag: 'home',
        queries: [
          { id: 'old-id', title: 'CPU', datasource_uid: 'prom', expr: 'up{x="CPU"}', unit: '%' },
          {
            id: expect.stringMatching(/^free-memory-[a-z0-9]{5}$/),
            title: 'Free memory',
            datasource_uid: 'prom',
            expr: 'up{x="Free memory"}',
          },
        ],
      },
      secret: { service_account_token: '' },
    })
    expect(GRAFANA_FORM.read(formOf([['base_url', 'https://g']])).config).not.toHaveProperty(
      'queries',
    )
  })

  it('shows what is saved, and suggests the data sources that were found', () => {
    const queries = [{ id: 'cpu', title: 'CPU', datasource_uid: 'prom', expr: 'a < b' }]
    const html = renderPage(
      GRAFANA_FORM.fields(
        connectorOf({ kind: 'grafana', config: { queries } }),
        snapshotOf(payload),
      ),
    )

    expect(html).toContain('name="query_id" value="cpu"')
    expect(html).toContain('a &lt; b')
    expect(html).toContain('<option value="prom">Prometheus (prometheus)</option>')
    expect(html).toMatch(/name="service_account_token"(?![^>]*required)/)
    expect(renderPage(GRAFANA_FORM.fields(null))).not.toContain('<datalist')
  })
})

const widget = (summary: object, config?: Record<string, unknown>, more: object = {}) =>
  renderPage(
    <GrafanaAlerts
      connectors={[connector]}
      summaries={{ c1: snapshotOf({ ...payload, summary, ...more }) }}
      config={config}
    />,
  )

describe('the widget', () => {
  it('sums up the alerts, with a link to them', () => {
    const html = widget(payload.summary)

    expect(html).toContain('href="/grafana?connector=c1"')
    expect(html).toContain('63% normal')
    expect(html).toContain('lein-bar')
    expect(html).toContain('1 / 2')
  })

  it('has only numbers when it is compact, and nothing new on it without a config', () => {
    const compact = widget(payload.summary, { density: 'compact' })

    expect(compact).toMatch(/Normal<\/dt><dd[^>]*>5</)
    expect(compact).not.toMatch(/lein-bar|DiskFull|Nodes<|12\.3%/)
    expect(widget(payload.summary, {})).toBe(widget(payload.summary))
    expect(widget(payload.summary)).not.toMatch(/DiskFull|12\.3%|<h3/)
  })

  it('has alerts, metrics and dashboards when it is detailed', () => {
    const alert = { ...payload.alerts[0]!, labels: { severity: 'critical' } }
    const html = widget(payload.summary, { density: 'detailed' }, { alerts: [alert] })

    expect(html).toContain('&lt;b&gt;DiskFull&lt;/b&gt;')
    expect(html).toContain('title="Severity">critical<')
    expect(html).toContain('href="https://grafana.example.com/alerting/grafana/r1/view"')
    expect(html).toContain('for 1 h 0 min')
    expect(html).toContain('12.3%')
    expect(html).toContain('parse error')
    expect(html).toContain('href="https://grafana.example.com/d/d1"')
    expect(html).toContain('aria-label="Starred"')
    expect(html).not.toContain('href="javascript')
  })

  it('draws a metric that has more than one value', () => {
    const [cpu] = payload.queries
    const queries = [{ ...cpu!, times: [1, 2], values: [1, null] }]

    expect(widget(payload.summary, { show_metrics: true }, { queries })).toContain(
      'aria-label="CPU over the last hour"',
    )
  })

  it('lists what fires first, up to a number', () => {
    const alerts = Array.from({ length: 7 }, (_, index) => ({
      ...payload.alerts[1]!,
      name: `rule-${index}`,
      silenced: false,
      state: index === 6 ? ('firing' as const) : ('pending' as const),
    }))
    const html = widget(payload.summary, { show_firing_list: true }, { alerts })

    expect(html).toMatch(/rule-6[^]*rule-0[^]*rule-3/)
    expect(html).not.toContain('rule-4')
    expect(html).toContain('>2 more</a>')
    expect(
      widget(payload.summary, { show_firing_list: true, max_items: 10 }, { alerts }),
    ).toContain('rule-4')
    expect(widget(payload.summary, { show_firing_list: true }, { alerts: [] })).toContain(
      'Nothing fires.',
    )
  })

  it('has no bar when the rules are not known', () => {
    expect(widget({ ...payload.summary, alerts_total: null, alerts_normal: null })).not.toContain(
      'lein-bar',
    )
  })
})
