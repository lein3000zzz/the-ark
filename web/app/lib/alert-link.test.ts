import { describe, expect, it } from 'vitest'

import { alertLink, NEW_ALERT, readPrefill, type AlertPrefill } from './alert-link'

const read = (link: string) => readPrefill(new URL(link, 'https://ark.example.com').searchParams)

describe('alertLink', () => {
  it('leads to the dialog for a new rule', () => {
    expect(
      alertLink({
        source_kind: 'connector',
        source_id: 'c1',
        connector_kind: 'proxmox',
        signal: 'node.mem_pct',
        entity: 'pve',
      }),
    ).toBe(
      '/alerts?tab=rules&new=1&source_kind=connector&source_id=c1&connector_kind=proxmox&signal=node.mem_pct&entity=pve',
    )
  })

  it('leaves out what is empty', () => {
    expect(alertLink({ source_kind: 'bookmark', source_id: 'b1', signal: '' })).toBe(
      '/alerts?tab=rules&new=1&source_kind=bookmark&source_id=b1',
    )
  })
})

describe('readPrefill', () => {
  it.each<AlertPrefill>([
    { source_kind: 'bookmark', source_id: 'b1' },
    { source_kind: 'connector' },
    { source_kind: 'connector', connector_kind: 'tailscale', signal: 'device.key_expiry' },
    { source_kind: 'connector', source_id: 'c1', signal: 'storage.used_pct', entity: 'a&b=ü/1 %' },
  ])('reads what alertLink wrote: %o', (prefill) => {
    expect(read(alertLink(prefill))).toEqual(prefill)
  })

  it('has nothing to fill in for an empty dialog', () => {
    expect(read(NEW_ALERT)).toBeNull()
  })

  it('has nothing to say unless a new rule is asked for', () => {
    expect(read('/alerts?tab=rules&source_kind=bookmark&source_id=b1')).toBeNull()
    expect(read('/alerts?new=0&source_kind=bookmark')).toBeNull()
  })

  it('takes no source that there is not', () => {
    expect(read('/alerts?new=1&source_kind=ark&source_id=x')).toBeNull()
    expect(read('/alerts?new=1&source_id=x')).toBeNull()
  })

  it('ignores what is blank, and the kind of connector of a bookmark', () => {
    expect(read('/alerts?new=1&source_kind=bookmark&source_id=%20&connector_kind=proxmox')).toEqual(
      {
        source_kind: 'bookmark',
      },
    )
  })
})
