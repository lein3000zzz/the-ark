import { describe, expect, it } from 'vitest'

import { readAssertions, type Assertions } from '~/lib/assertions'
import { renderPage } from '~/lib/render.fixture'

import { AssertionFields } from './assertion-fields'

const shown = (saved?: Assertions) => renderPage(<AssertionFields saved={saved} problem={null} />)

/** What a browser would send of the form if nothing was changed in it. */
function untouched(html: string): FormData {
  const form = new FormData()

  for (const [input] of html.matchAll(/<input[^>]*>/g)) {
    form.set(/name="([^"]*)"/.exec(input)![1]!, /value="([^"]*)"/.exec(input)?.[1] ?? '')
  }

  form.set('json_op', /<option value="(\w+)" selected=""/.exec(html)![1]!)

  return form
}

describe('AssertionFields', () => {
  it.each<Assertions>([
    {},
    { expected_statuses: [200, 401, 403] },
    { json_path: 'db.healthy', json_op: 'exists' },
    {
      expected_statuses: [200],
      body_contains: 'ready',
      body_not_contains: 'error',
      json_path: 'checks.0.latency',
      json_op: 'lte',
      json_value: '20',
      header_name: 'Content-Type',
      header_contains: 'json',
      max_latency_ms: 500,
    },
  ])('gives back what was saved: %o', (saved) => {
    expect(readAssertions(untouched(shown(saved)))).toEqual({ ok: true, assertions: saved })
  })

  it('is open when something is set', () => {
    expect(shown()).not.toMatch(/<details[^>]* open/)
    expect(shown({})).not.toMatch(/<details[^>]* open/)
    expect(shown({ max_latency_ms: 500 })).toMatch(/<details[^>]* open/)
  })

  it('asks for a value only if there is something to compare', () => {
    expect(shown()).not.toContain('JSON value')
    expect(shown({ json_path: 'a', json_op: 'gte', json_value: '1' })).toContain('JSON value')
  })

  it('says at the field what is wrong with it', () => {
    const html = renderPage(
      <AssertionFields
        saved={undefined}
        problem={{ field: 'expected_statuses', text: '2xx is not a status' }}
      />,
    )

    expect(html).toContain('2xx is not a status')
    expect(html.match(/aria-invalid="true"/g)).toHaveLength(1)
    expect(html).not.toContain('Empty is all below 400.')
  })
})
