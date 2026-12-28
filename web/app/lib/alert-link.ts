/** What a new alert rule is about, for whoever sends someone to the page where it is made. */
export interface AlertPrefill {
  source_kind: 'bookmark' | 'connector'
  /** One bookmark or connector. Without it, the rule is about all of them, or all of one kind. */
  source_id?: string
  /** The kind of the connector, or of all the connectors that the rule is about. */
  connector_kind?: string
  /** The key of a signal, such as node.mem_pct. Without it, the rule is about being down. */
  signal?: string
  /** Narrows it down to one thing that the source reports, such as a node. */
  entity?: string
}

/** Opens the dialog for a new rule with nothing filled in. */
export const NEW_ALERT = '/alerts?tab=rules&new=1'

const OPTIONAL = ['source_id', 'connector_kind', 'signal', 'entity'] as const

/** Leads to the dialog for a new rule, filled in. What is empty is left out of the address. */
export function alertLink(prefill: AlertPrefill): string {
  const params = new URLSearchParams({ source_kind: prefill.source_kind })

  for (const key of OPTIONAL) {
    if (prefill[key]) params.set(key, prefill[key])
  }

  return `${NEW_ALERT}&${params}`
}

/**
 * What a new rule is about, going by an address that alertLink made.
 *
 * Null says that there is nothing to fill in, not that no dialog was asked for: NEW_ALERT has new=1
 * and nothing else, which is for the page to look at. Whether there is such a source or signal is
 * not known here either.
 */
export function readPrefill(params: URLSearchParams): AlertPrefill | null {
  const source = params.get('source_kind')

  if (params.get('new') !== '1' || (source !== 'bookmark' && source !== 'connector')) return null

  const prefill: AlertPrefill = { source_kind: source }

  for (const key of OPTIONAL) {
    const value = params.get(key)?.trim()
    if (value && (key !== 'connector_kind' || source === 'connector')) prefill[key] = value
  }

  return prefill
}
