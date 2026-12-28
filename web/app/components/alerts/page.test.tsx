import type { ComponentProps } from 'react'
import { describe, expect, it } from 'vitest'

import { alertsData } from '~/lib/alert-rules.fixture'
import { alertLink } from '~/lib/alert-link'
import { renderPage } from '~/lib/render.fixture'
import AlertsPage from '~/routes/_app.alerts'

const props = {
  loaderData: { data: alertsData(), loadedAt: '2026-01-02T12:00:00Z' },
} as ComponentProps<typeof AlertsPage>
const render = (address: string) => renderPage(<AlertsPage {...props} />, address)

const selected = (html: string) => html.match(/id="tab-(\w+)"[^>]*aria-selected="true"/)?.[1]

describe('the page of the alerts', () => {
  it.each([
    ['/', 'incidents'],
    ['/?tab=rules', 'rules'],
    ['/?tab=channels', 'channels'],
    ['/?tab=quiet', 'quiet'],
    ['/?tab=nonsense', 'incidents'],
  ])('%s opens %s', (address, tab) => {
    expect(selected(render(address))).toBe(tab)
  })

  it('opens no dialog on the server, whatever the address asks for', () => {
    const address = alertLink({ source_kind: 'bookmark', source_id: 'b1' })
    const html = render(address.replace('/alerts', '/'))

    expect(selected(html)).toBe('rules')
    expect(html).not.toContain('<dialog')
  })
})
