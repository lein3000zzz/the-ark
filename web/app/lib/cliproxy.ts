/** What a snapshot of CLIProxy has in it. The API's document leaves that to each connector. */
export interface CLIProxyPayload {
  summary: CLIProxySummary
  in_flight: {
    total: number
    oldest_started_at: string | null
    by_provider: Record<string, number>
  } | null
  accounts: CLIProxyAccount[]
  quotas: CLIProxyQuota[]
  usage: CLIProxyUsage
  notes: { part: string; message: string }[]
}

/** A null is what this version of the proxy does not say. */
export interface CLIProxySummary {
  version: string
  in_flight: number | null
  accounts_total: number | null
  accounts_healthy: number | null
  accounts_cooldown: number | null
  accounts_error: number | null
  accounts_disabled: number | null
  /** The numbers of requests and tokens are since the proxy was started. */
  requests_total: number | null
  requests_failed: number | null
  error_rate_pct: number | null
  tokens_total: number | null
  /** Of the last hour, or null without a request in it. */
  recent_error_rate_pct: number | null
  /** The window of each provider that has the least left. */
  lowest_quotas: {
    provider: string
    /** The key of its history. */
    key: string
    account: string
    window: string
    remaining_pct: number
    resets_at: string | null
  }[]
}

export interface CLIProxyAccount {
  id: string
  provider: string
  label: string
  plan: string
  status: 'active' | 'cooldown' | 'disabled' | 'error'
  message: string
  retry_at: string | null
  model_cooldowns: { model: string; reason: string; retry_at: string | null }[]
  requests: number
  failed: number
  updated_at: string | null
}

export interface CLIProxyQuota {
  account_id: string
  provider: string
  account: string
  /** What it is a limit on, or empty for everything. */
  group: string
  window: string
  remaining_pct: number
  resets_at: string | null
  observed_at: string | null
  /** Whether the window has ended since the provider last said something. */
  renewed: boolean
  disabled: boolean
}

export interface CLIProxyUsage {
  requests_total: number | null
  requests_failed: number | null
  error_rate_pct: number | null
  tokens_total: number | null
  tokens_input: number | null
  tokens_output: number | null
  tokens_cached: number | null
  tokens_reasoning: number | null
  recent: { requests: number; failed: number; error_rate_pct: number | null } | null
  models: CLIProxyModel[]
  api_keys: CLIProxyKey[]
}

export interface CLIProxyModel {
  model: string
  requests: number
  failed: number
  error_rate_pct: number
  tokens_total: number
  tokens_input: number
  tokens_output: number
  tokens_cached: number
}

export interface CLIProxyKey {
  /** The start of the key, never all of it. */
  name: string
  kind: 'client' | 'provider'
  provider: string
  host: string
  requests: number
  failed: number
  error_rate_pct: number
  tokens_total: number | null
}

type Payload = Record<string, unknown> | undefined

const isObject = (value: unknown): value is Record<string, unknown> =>
  typeof value === 'object' && value !== null && !Array.isArray(value)

/** The summary of a snapshot, or null if there is none, as after a poll that failed. */
export function cliproxySummary(payload: Payload): CLIProxySummary | null {
  return isObject(payload?.summary) && Array.isArray(payload.summary.lowest_quotas)
    ? (payload.summary as unknown as CLIProxySummary)
    : null
}

export function cliproxyPayload(payload: Payload): CLIProxyPayload | null {
  return payload &&
    cliproxySummary(payload) &&
    [payload.accounts, payload.quotas, payload.notes].every(Array.isArray) &&
    isObject(payload.usage) &&
    [payload.usage.models, payload.usage.api_keys].every(Array.isArray)
    ? (payload as unknown as CLIProxyPayload)
    : null
}

/** From which percentage on little is left. The API goes by the same number. */
export const LOW_QUOTA = 10

export const isLow = ({ remaining_pct }: { remaining_pct: number }): boolean =>
  remaining_pct < LOW_QUOTA

/** The windows by provider. Within one, what has the least left comes first. */
export function groupQuotas(quotas: CLIProxyQuota[]): [string, CLIProxyQuota[]][] {
  const groups = new Map<string, CLIProxyQuota[]>()

  for (const quota of quotas) {
    groups.set(quota.provider, [...(groups.get(quota.provider) ?? []), quota])
  }

  return [...groups].map(([provider, windows]) => [
    provider,
    windows.toSorted((a, b) => a.remaining_pct - b.remaining_pct),
  ])
}

export function filterAccounts(accounts: CLIProxyAccount[], query: string): CLIProxyAccount[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)

  return accounts.filter(({ provider, label, plan, status, message }) => {
    const text = [provider, label, plan, status, message].join(' ').toLowerCase()

    return words.every((word) => text.includes(word))
  })
}
