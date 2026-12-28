import { describe, expect, it } from 'vitest'

import type { AlertSettingsBody } from '~/api/client'
import { settingsOf } from '~/lib/alert-rules.fixture'
import { renderPage } from '~/lib/render.fixture'

import { QuietTab } from './quiet'

const render = (more: Partial<AlertSettingsBody> = {}) =>
  renderPage(<QuietTab settings={settingsOf(more)} onReload={() => {}} />)

describe('QuietTab', () => {
  it('has the hours, and the zone that is saved until the browser is there', () => {
    const html = render({
      quiet_hours: { enabled: true, start: '22:30', end: '07:00', timezone: 'Europe/Berlin' },
      quiet_now: true,
    })

    expect(html).toContain('value="22:30"')
    expect(html).toContain('value="07:00"')
    expect(html).toContain('<option value="Europe/Berlin" selected="">Europe/Berlin</option>')
    expect(html).toContain('>Now</span>')
    expect(html).toContain('What is critical is sent at once')
  })

  it('never shows the address of the heartbeat, only that there is one', () => {
    const none = render()
    const saved = render({
      has_heartbeat_url: true,
      heartbeat_interval_sec: 90,
      last_ping_at: '2026-01-02T11:59:00Z',
      last_error: 'It answered 500',
    })

    expect(none).toContain('Save an address first.')
    expect(none).toContain('None has arrived yet.')
    expect(none).not.toContain('Remove the saved address')

    expect(saved).toContain('Saved. Leave blank to keep it')
    expect(saved).toContain('Remove the saved address')
    expect(saved).toContain('<option value="90" selected="">90 s</option>')
    expect(saved).toContain('Last arrived 2026-01-02 11:59 UTC')
    expect(saved).toContain('The last one failed: It answered 500')
  })

  it('says that it could not be loaded', () => {
    expect(renderPage(<QuietTab settings={null} onReload={() => {}} />)).toContain(
      'The settings could not be loaded',
    )
  })
})
