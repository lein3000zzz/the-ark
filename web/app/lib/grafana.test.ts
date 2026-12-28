import { describe, expect, it } from 'vitest'

import {
  filterDashboards,
  grafanaPayload,
  queriesOf,
  queryMetric,
  tagsOf,
  withIds,
  type GrafanaDashboard,
} from './grafana'

const dashboard = (title: string, folder = '', tags: string[] = []): GrafanaDashboard => ({
  uid: title,
  title,
  folder,
  tags,
  starred: false,
  url: '',
})

describe('dashboards', () => {
  const all = [
    dashboard('Nodes', 'Lab', ['linux', 'home']),
    dashboard('Disks', 'Lab', ['linux']),
    dashboard('Postgres', '', ['db']),
  ]
  const found = (tag: string, query: string) =>
    filterDashboards(all, tag, query).map(({ title }) => title)

  it('are found by a tag and by words', () => {
    expect(found('', '')).toEqual(['Nodes', 'Disks', 'Postgres'])
    expect(found('linux', '')).toEqual(['Nodes', 'Disks'])
    expect(found('', 'LAB home')).toEqual(['Nodes'])
    expect(found('db', 'nodes')).toEqual([])
  })

  it('have tags, the usual ones first', () => {
    expect(tagsOf(all)).toEqual(['linux', 'db', 'home'])
  })
})

const query = (id: string, title: string) => ({ id, title, datasource_uid: 'p', expr: 'up' })

describe('queries', () => {
  it('get IDs that the API accepts, and keep those they have', () => {
    const ids = withIds([
      query('', 'CPU of nodes (%)'),
      query('cpu', 'Another title'),
      query('', 'CPU'),
      query('', 'cpu!'),
      query('', 'Größe'),
      query('', '温度'),
      query('', 'x'.repeat(100)),
    ]).map(({ id }) => id)

    expect(ids[1]).toBe('cpu')
    expect(ids.map((id) => id.replace(/-[a-z0-9]{5}$/, ''))).toEqual([
      'cpu-of-nodes',
      'cpu',
      'cpu',
      'cpu',
      'gr-e',
      'metric',
      'x'.repeat(40),
    ])
    expect(new Set(ids).size).toBe(ids.length)
    expect(ids.every((id) => /^[a-z0-9_-]{1,64}$/.test(id))).toBe(true)
  })

  it('are read from any config', () => {
    expect(queriesOf({})).toEqual([])
    expect(queriesOf({ queries: 'x' })).toEqual([])
    expect(queriesOf({ queries: [null, { id: 'a', title: 1, unit: '%' }] })).toEqual([
      { id: 'a', title: '', datasource_uid: '', expr: '', unit: '%', legend: '' },
    ])
    expect(queryMetric('cpu')).toBe('query.cpu')
  })
})

it('does not take a snapshot of another shape', () => {
  const lists = {
    alerts: [],
    rule_problems: [],
    queries: [],
    dashboards: [],
    datasources: [],
    notes: [],
  }

  expect(grafanaPayload(undefined)).toBeNull()
  expect(grafanaPayload({})).toBeNull()
  expect(grafanaPayload({ summary: {} })).toBeNull()
  expect(grafanaPayload({ ...lists, summary: {}, notes: null })).toBeNull()
  expect(grafanaPayload({ ...lists, summary: {} })).not.toBeNull()
})
