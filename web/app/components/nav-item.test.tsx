import { describe, expect, it } from 'vitest'

import { renderPage } from '~/lib/render.fixture'

import { CommandPalette } from './command-palette'
import { AlertsNavItem } from './nav-item'

const entry = (firing: number | null) => renderPage(<AlertsNavItem firing={firing} />)

describe('AlertsNavItem', () => {
  it('says how many are firing', () => {
    expect(entry(3)).toContain('href="/alerts"')
    expect(entry(3)).toContain('aria-label="Alerts, 3 firing"')
    expect(entry(3)).toMatch(/lein-chip[^>]*>3</)
  })

  it('has no badge when nothing is, or nobody knows', () => {
    for (const html of [entry(0), entry(null)]) {
      expect(html).toContain('Alerts')
      expect(html).not.toMatch(/lein-chip|aria-label/)
    }
  })

  it('stays small however many there are', () => {
    expect(entry(250)).toContain('aria-label="Alerts, 250 firing"')
    expect(entry(250)).toContain('>99+<')
  })
})

describe('CommandPalette', () => {
  it('leads to the alerts, and to a new rule', () => {
    const html = renderPage(<CommandPalette onClose={() => {}} />)

    expect(html).toMatch(/id="[^"]*page-\/alerts"/)
    expect(html).toContain('>Add alert rule<')
  })
})
