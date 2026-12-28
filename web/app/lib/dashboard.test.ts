import { describe, expect, it } from 'vitest'

import type { HistoryBody, WidgetBody } from '~/api/client'

import { formatShare, formatTick, lonely, mean, metricOf } from './chart'
import { filterCommands, fits, kindLabel } from './commands'
import { toggledLayoutPath } from './edit-layout'
import { move, placesOf, resize } from './layout'
import { isPath, webAddress } from './links'

const widget = (id: string, col_span = 1) => ({ id, col_span }) as WidgetBody

describe('layout', () => {
  it('moves one thing and keeps the rest in order', () => {
    const list = ['a', 'b', 'c', 'd']

    expect(move(list, 0, 2)).toEqual(['b', 'c', 'a', 'd'])
    expect(move(list, 3, 0)).toEqual(['d', 'a', 'b', 'c'])
    expect(move(list, 1, 99)).toEqual(['a', 'c', 'd', 'b'])
    expect(move(list, 0, -1)).toBe(list)
    expect(move(list, 9, 0)).toBe(list)
  })

  it('keeps a width within the grid', () => {
    const widgets = [widget('a'), widget('b', 2)]

    expect(placesOf(resize(widgets, 'b', 9))).toEqual([
      { id: 'a', col_span: 1 },
      { id: 'b', col_span: 4 },
    ])
    expect(placesOf(resize(widgets, 'b', 0))[1]).toEqual({ id: 'b', col_span: 1 })
  })
})

describe('links', () => {
  it.each(['https://nas.example.com/', 'http://10.0.0.5:8080/x?y#z'])('opens %s', (address) => {
    expect(webAddress(address)).toBe(address)
  })

  it.each([
    'javascript:alert(1)',
    'JAVASCRIPT:alert(1)',
    'data:text/html,x',
    'file:///x',
    '',
    '/x',
  ])('does not open %j', (address) => {
    expect(webAddress(address)).toBeUndefined()
  })

  it('tells a page from another site', () => {
    expect(isPath('/proxmox?q=web')).toBe(true)
    expect(isPath('/')).toBe(true)
    expect(
      ['//evil.example', '/\\evil.example', 'https://x', 'javascript:x', ''].some(isPath),
    ).toBe(false)
  })
})

describe('commands', () => {
  const commands = [
    { id: '1', title: 'Mail settings', hint: 'Page', keywords: 'smtp' },
    { id: '2', title: 'Settings', hint: 'Page' },
    { id: '3', title: 'Sign out', hint: 'Account', keywords: 'logout' },
  ]
  const find = (query: string) => filterCommands(commands, query).map(({ id }) => id)

  it('finds by every word, whatever starts with it first', () => {
    expect(find('')).toEqual(['1', '2', '3'])
    expect(find('SETT')).toEqual(['2', '1'])
    expect(find('settings mail')).toEqual(['1'])
    expect(find(' logout ')).toEqual(['3'])
    expect(find('nothing')).toEqual([])
  })

  it('keeps of an older answer only what fits', () => {
    const hit = { kind: 'bookmark', title: 'Plex', subtitle: 'Films at home', url: '/' }

    expect(fits(hit, 'PLEX home')).toBe(true)
    expect(fits(hit, 'jellyfin')).toBe(false)
  })

  it('names what a connector found', () => {
    expect(kindLabel('bookmark')).toBe('Bookmark')
    expect(kindLabel('virtual_machine')).toBe('Virtual machine')
  })

  it('switches the layout editor on from any page, and off on its own', () => {
    expect(toggledLayoutPath({ pathname: '/', search: '' })).toBe('/?edit=1')
    expect(toggledLayoutPath({ pathname: '/', search: '?edit=1' })).toBe('/')
    expect(toggledLayoutPath({ pathname: '/settings', search: '?tab=mail' })).toBe('/?edit=1')
  })
})

describe('chart', () => {
  const history: HistoryBody = {
    range: '7d',
    step_sec: 3600,
    times: [0, 3600],
    series: [{ key: 'latency_ms', avg: [5, null], min: [1, null], max: [9, null] }],
  }

  it('takes one metric out of a history', () => {
    expect(metricOf(history, 'latency_ms')).toEqual({
      times: [0, 3600],
      values: [5, null],
      low: [1, null],
      high: [9, null],
    })
    expect(metricOf({ ...history, step_sec: 0 }, 'latency_ms')).toEqual({
      times: [0, 3600],
      values: [5, null],
    })
    expect(metricOf(history, 'cpu').values).toEqual([null, null])
  })

  it('counts only what was measured', () => {
    expect(mean([1, null, 3])).toBe(2)
    expect(mean([null])).toBeNull()
    expect(formatShare(1)).toBe('100%')
    expect(formatShare(0.9999)).toBe('99.9%')
    expect(formatShare(0)).toBe('0.0%')
  })

  it('finds the points that a line would not show', () => {
    expect(lonely([1, null, 2, 3, null, 0])).toEqual([0, 5])
    expect(lonely([4])).toEqual([0])
    expect(lonely([])).toEqual([])
  })

  it('labels the axis by the hour or by the day', () => {
    expect(formatTick(Date.UTC(2026, 0, 5, 13, 30) / 1000, 1800)).toBe('13:30')
    expect(formatTick(Date.UTC(2026, 0, 5) / 1000, 86_400)).toBe('01-05')
  })
})
