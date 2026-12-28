import { describe, expect, it } from 'vitest'

import { expectsAnything, parseStatuses, readAssertions } from './assertions'

function filled(values: Record<string, string>): FormData {
  const form = new FormData()

  for (const [name, value] of Object.entries(values)) {
    form.set(name, value)
  }

  return form
}

describe('parseStatuses', () => {
  it.each([
    ['200, 401, 403', [200, 401, 403]],
    ['200', [200]],
    [' 403;200  401,, ', [200, 401, 403]],
    ['204,204', [204]],
    ['200, 599', [200, 599]],
    ['', []],
    [' , ', []],
  ])('reads %j', (text, value) => {
    expect(parseStatuses(text)).toEqual({ ok: true, value })
  })

  it.each([
    ['200, 2xx', '2xx'],
    ['199', '199'],
    ['600', '600'],
    ['200-299', '200-299'],
    ['200.5', '200.5'],
    ['0200', '0200'],
    ['-200', '-200'],
  ])('says what is wrong with %j', (text, wrong) => {
    expect(parseStatuses(text)).toEqual({
      ok: false,
      text: expect.stringContaining(`${wrong} is not a status from 200 to 599`),
    })
  })

  it('takes no more than the API does, not counting what is there twice', () => {
    const statuses = Array.from({ length: 21 }, (_, index) => 200 + index)

    expect(parseStatuses(statuses.slice(1).join()).ok).toBe(true)
    expect(parseStatuses([...statuses.slice(1), 201].join()).ok).toBe(true)
    expect(parseStatuses(statuses.join())).toMatchObject({
      text: expect.stringContaining('at most 20'),
    })
  })
})

describe('readAssertions', () => {
  it('has nothing in it when all is empty', () => {
    const form = filled({
      expected_statuses: ' ',
      max_latency_ms: '',
      body_contains: '',
      json_path: ' ',
      json_op: 'exists',
      header_name: '',
    })

    expect(readAssertions(form)).toEqual({ ok: true, assertions: {} })
  })

  it('takes texts as they are', () => {
    expect(readAssertions(filled({ body_contains: ' ok ', body_not_contains: 'error' }))).toEqual({
      ok: true,
      assertions: { body_contains: ' ok ', body_not_contains: 'error' },
    })
  })

  it('leaves a value without a path for the API to refuse', () => {
    expect(readAssertions(filled({ json_op: 'eq', json_value: 'true' }))).toEqual({
      ok: true,
      assertions: { json_value: 'true' },
    })
  })

  it('says which field is wrong', () => {
    expect(readAssertions(filled({ expected_statuses: 'ok' }))).toMatchObject({
      ok: false,
      problem: { field: 'expected_statuses' },
    })

    for (const latency of ['0', '10001', '1.5', '-1', '1e3', 'fast']) {
      expect(readAssertions(filled({ max_latency_ms: latency }))).toMatchObject({
        ok: false,
        problem: { field: 'max_latency_ms', text: expect.stringContaining('from 1 to 10000') },
      })
    }
  })
})

describe('expectsAnything', () => {
  it('says whether something is set', () => {
    expect(expectsAnything(undefined)).toBe(false)
    expect(expectsAnything({})).toBe(false)
    expect(expectsAnything({ expected_statuses: [], body_contains: '' })).toBe(false)
    expect(expectsAnything({ expected_statuses: [200] })).toBe(true)
    expect(expectsAnything({ max_latency_ms: 5 })).toBe(true)
  })
})
