import type { components } from '~/api/schema'

import { formatUntil } from './units'

export type CLIProxyAction = components['schemas']['CLIProxyActionRequest']
type Logs = components['schemas']['CLIProxyLogs']
type ConnectorBody = components['schemas']['ConnectorBody']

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
  models: CLIProxyModel[]
  plugins: CLIProxyPlugin[]
  /** Settings that are on or off, or null if this version does not have them. */
  switches: Record<CLIProxySwitch, boolean | null>
  capabilities: { allow_management_actions: boolean }
  usage: CLIProxyUsage
  notes: { part: string; message: string }[]
}

/** A null is what this version of the proxy does not say. */
export interface CLIProxySummary {
  version: string
  /** The newest release there is, or empty when nobody could tell. */
  latest_version: string
  update_available: boolean
  in_flight: number | null
  accounts_total: number | null
  accounts_healthy: number | null
  accounts_cooldown: number | null
  accounts_error: number | null
  accounts_disabled: number | null
  models_total: number | null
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
  /** What actions name the account by, or empty if it has none. */
  auth_index: string
  file_name: string
  /** Whether it is a key from the config of the proxy, which is not listed while it is off. */
  runtime_only: boolean
  provider: string
  label: string
  plan: string
  tier: string
  tier_id: string
  status: 'active' | 'cooldown' | 'disabled' | 'error'
  message: string
  retry_at: string | null
  model_cooldowns: { model: string; reason: string; retry_at: string | null }[]
  requests: number
  failed: number
  updated_at: string | null
  priority: number | null
  weight: number | null
  /** The last hour in parts of ten minutes, the last of which is now. */
  recent_requests: { success: number; failed: number }[]
  supports_quota: boolean
  quota_summary: CLIProxyMetric[]
  quota_observed_at: string | null
  models_count: number | null
  /** Names of models, or patterns with a star in them. */
  excluded_models: string[]
}

/** A number that a provider has for an account, such as a balance. */
export interface CLIProxyMetric {
  key: string
  label: string
  value: number
  unit: string
  format: 'number' | 'currency'
  currency: string
  /** The plugin that said so, or empty. */
  plugin: string
}

/** A model that some of the accounts serve, or leave out. */
export interface CLIProxyModel {
  id: string
  display_name: string
  owned_by: string
  providers: string[]
  /** The IDs of those that serve it. There may be more than are named. */
  accounts: string[]
  accounts_total: number
  available_count: number
  excluded_by: string[]
  cooling_down: { account_id: string; reason: string; retry_at: string | null }[]
}

export interface CLIProxyPlugin {
  id: string
  name: string
  version: string
  enabled: boolean
  effective_enabled: boolean
  priority: number | null
  supports_oauth: boolean
  supports_quota: boolean
  quota_provider: string
}

export type CLIProxySwitch = NonNullable<CLIProxyAction['key']>

export interface CLIProxyQuota {
  account_id: string
  provider: string
  account: string
  /** What it is a limit on, or empty for everything. */
  group: string
  window: string
  description: string
  /** The plugin that said so, or empty. */
  plugin: string
  remaining_pct: number
  resets_at: string | null
  observed_at: string | null
  /** How far the clock that resets_at goes by is ahead of ours. */
  server_time_offset_ms: number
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
  models: CLIProxyModelUsage[]
  api_keys: CLIProxyKey[]
}

export interface CLIProxyModelUsage {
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
    [payload.accounts, payload.quotas, payload.notes, payload.models, payload.plugins].every(
      Array.isArray,
    ) &&
    isObject(payload.switches) &&
    isObject(payload.capabilities) &&
    isObject(payload.usage) &&
    [payload.usage.models, payload.usage.api_keys].every(Array.isArray)
    ? (payload as unknown as CLIProxyPayload)
    : null
}

/** From which percentage on little is left. The API goes by the same number. */
export const LOW_QUOTA = 10

export const isLow = ({ remaining_pct }: { remaining_pct: number }): boolean =>
  remaining_pct < LOW_QUOTA

/** What is known of the quota of one account. */
export interface AccountQuota {
  account: CLIProxyAccount
  /** What has the least left comes first. */
  windows: CLIProxyQuota[]
}

/**
 * The accounts that have a quota, by provider. Those that can be asked about are among them even
 * when nothing came of it, as they can be asked again.
 */
export function groupQuotas(
  accounts: CLIProxyAccount[],
  quotas: CLIProxyQuota[],
): [provider: string, accounts: AccountQuota[]][] {
  const groups = new Map<string, AccountQuota[]>()

  for (const account of accounts) {
    const windows = quotas
      .filter(({ account_id, disabled }) => account_id === account.id && !disabled)
      .toSorted((a, b) => a.remaining_pct - b.remaining_pct)
    const known = windows.length > 0 || account.quota_summary.length > 0 || account.supports_quota

    if (known && account.status !== 'disabled') {
      groups.set(account.provider, [...(groups.get(account.provider) ?? []), { account, windows }])
    }
  }

  return [...groups]
}

/** How long until a window ends, by the clock of the provider. */
export const quotaUntil = (
  { resets_at, server_time_offset_ms }: CLIProxyQuota,
  now: number,
): string | null => formatUntil(resets_at, now + server_time_offset_ms)

const NUMBERS = new Intl.NumberFormat('en', { maximumFractionDigits: 2 })

/** Writes a balance with its currency or its unit. */
export function formatMetric({ value, unit, format, currency }: CLIProxyMetric): string {
  if (format === 'currency') {
    try {
      return new Intl.NumberFormat('en', { style: 'currency', currency }).format(value)
    } catch {
      return `${NUMBERS.format(value)} ${currency}`
    }
  }

  const text = NUMBERS.format(value)

  return unit === '%' ? `${text}%` : [text, unit].filter(Boolean).join(' ')
}

export function filterAccounts(accounts: CLIProxyAccount[], query: string): CLIProxyAccount[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)

  return accounts.filter(({ provider, label, plan, status, message }) => {
    const text = [provider, label, plan, status, message].join(' ').toLowerCase()

    return words.every((word) => text.includes(word))
  })
}

const URGENCY: Record<CLIProxyAccount['status'], number> = {
  error: 0,
  cooldown: 1,
  active: 2,
  disabled: 3,
}

/** The accounts for a short list: those with a problem first, then those with the most to do. */
export const listedAccounts = (accounts: CLIProxyAccount[]): CLIProxyAccount[] =>
  accounts.toSorted((a, b) => URGENCY[a.status] - URGENCY[b.status] || b.requests - a.requests)

/** The windows of every account that is on, by provider, what has the least left first. */
export const listedQuotas = (quotas: CLIProxyQuota[]): CLIProxyQuota[] =>
  quotas
    .filter(({ disabled }) => !disabled)
    .toSorted(
      (a, b) => a.provider.localeCompare(b.provider, 'en') || a.remaining_pct - b.remaining_pct,
    )

export type ModelState = 'all' | 'available' | 'cooling' | 'excluded'

/** Whether a model is in a state. It can be in several, as each account has its own. */
export function isInState(model: CLIProxyModel, state: ModelState): boolean {
  switch (state) {
    case 'available':
      return model.available_count > 0
    case 'cooling':
      return model.cooling_down.length > 0
    case 'excluded':
      return model.excluded_by.length > 0
    default:
      return true
  }
}

export interface ModelFilter {
  query: string
  provider: string
  state: ModelState
}

export function filterModels(
  models: CLIProxyModel[],
  { query, provider, state }: ModelFilter,
): CLIProxyModel[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)

  return models.filter((model) => {
    const text = [model.id, model.display_name, model.owned_by, ...model.providers]
      .join(' ')
      .toLowerCase()

    return (
      words.every((word) => text.includes(word)) &&
      (!provider || model.providers.includes(provider)) &&
      isInState(model, state)
    )
  })
}

/** What an account serves, as far as the models name it. */
export const modelsOf = (models: CLIProxyModel[], account: string): CLIProxyModel[] =>
  models.filter(({ accounts }) => accounts.includes(account))

export type ProxyTab = 'quotas' | 'models' | 'accounts' | 'logs'

const TABS: ProxyTab[] = ['quotas', 'models', 'accounts', 'logs']

/** The tab that an address is about. A link to an account leads to where the accounts are. */
export function tabOf(params: URLSearchParams): ProxyTab {
  const named = TABS.find((tab) => tab === params.get('tab'))

  return named ?? (params.has('account') ? 'accounts' : 'quotas')
}

/** The other accounts that come from the same file. */
export const sharingFile = (
  accounts: CLIProxyAccount[],
  { id, file_name }: CLIProxyAccount,
): CLIProxyAccount[] =>
  file_name && !file_name.includes('[hidden]')
    ? accounts.filter((other) => other.file_name === file_name && other.id !== id)
    : []

/**
 * Why nothing can be changed on a proxy, or null if it can. The API goes by the config of the
 * connector as well, which is newer than what was read when the proxy does not answer.
 */
export function whyReadOnly({
  enabled,
  config,
}: Pick<ConnectorBody, 'enabled' | 'config'>): string | null {
  if (config.allow_management_actions !== true) {
    return 'Management actions are turned off for this connector.'
  }

  return enabled ? null : 'This connector is paused.'
}

/** How an action names an account, or null if there is no way to. */
export function namesAccount({
  auth_index,
  file_name,
}: CLIProxyAccount): Pick<CLIProxyAction, 'auth_index' | 'name'> | null {
  if (auth_index) {
    return { auth_index }
  }

  // With a part of it hidden, it is the name of nothing.
  return file_name && !file_name.includes('[hidden]') ? { name: file_name } : null
}

/** How many lines of a log are kept in the page. */
const MOST_LINES = 5000

/** What was read of a log, after what was there before it. */
export const appendLogs = (before: Logs | null, read: Logs): Logs =>
  before?.next_cursor && read.logging_to_file && !read.cursor_reset
    ? {
        ...read,
        next_cursor: read.next_cursor || before.next_cursor,
        lines: [...before.lines, ...read.lines].slice(-MOST_LINES),
      }
    : read
