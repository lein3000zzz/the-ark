import { renderToStaticMarkup } from 'react-dom/server'
import { describe, expect, it } from 'vitest'

import type { HealthReport } from '~/api/client'

import { HealthWidget } from './health-widget'

const healthy: HealthReport = {
  status: 'ok',
  database: { status: 'up', latencyMs: 1.23 },
  timestamp: '2026-01-02T03:04:05.678Z',
}

const render = (health: HealthReport | null) =>
  renderToStaticMarkup(<HealthWidget health={health} />)

describe('HealthWidget', () => {
  it('shows a healthy installation', () => {
    const html = render(healthy)

    expect(html).toContain('Operational')
    expect(html).toContain('1.2 ms')
    expect(html).toContain('03:04:05 UTC')
  })

  it('shows a database that is down', () => {
    const html = render({
      ...healthy,
      status: 'degraded',
      database: { status: 'down', latencyMs: 2000 },
    })

    expect(html).toContain('Degraded')
    expect(html).not.toMatch(/\d ms/)
  })

  it('shows an API that does not answer', () => {
    expect(render(null)).toContain('Unreachable')
  })
})
