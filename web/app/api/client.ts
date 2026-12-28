import createClient, { type Client } from 'openapi-fetch'

import type { components, paths } from './schema'

export type ApiClient = Client<paths>
export type HealthReport = components['schemas']['HealthReport']
export type MetaReport = components['schemas']['MetaReport']
export type MeReport = components['schemas']['MeReport']
export type LoginReport = components['schemas']['LoginReport']
export type SessionBody = components['schemas']['SessionBody']
export type DeviceBody = components['schemas']['DeviceBody']
export type MailBody = components['schemas']['MailBody']
export type AuditPage = components['schemas']['AuditPage']
export type AuditBody = components['schemas']['AuditBody']
export type BookmarkBody = components['schemas']['BookmarkBody']
export type BookmarkRequest = components['schemas']['BookmarkRequest']
export type ProbeBody = components['schemas']['ProbeBody']
export type WidgetBody = components['schemas']['WidgetBody']
export type ConnectorBody = components['schemas']['ConnectorBody']
export type ConnectorReport = components['schemas']['ConnectorReport']
export type ConnectorSettings = components['schemas']['ConnectorSettings']
export type SnapshotBody = components['schemas']['SnapshotBody']
export type PowerRequest = components['schemas']['PowerRequest']
export type CLIProxyLogs = components['schemas']['CLIProxyLogs']
export type CLIProxyErrorLog = components['schemas']['CLIProxyErrorLog']
export type CLIProxyErrorLogBody = components['schemas']['CLIProxyErrorLogBody']
export type HistoryBody = components['schemas']['HistoryBody']
export type EmbedBody = components['schemas']['EmbedBody']
export type EmbedRequest = components['schemas']['EmbedRequest']
export type EmbedSettings = components['schemas']['EmbedSettings']
export type EmbedView = components['schemas']['EmbedView']
export type LiveEvents = components['schemas']['LiveEvents']
export type UpdateReport = components['schemas']['UpdateReport']
export type UpdateJobBody = components['schemas']['UpdateJobBody']
export type PluginList = components['schemas']['PluginList']
export type PluginManifest = components['schemas']['PluginManifest']
export type ExternalPluginBody = components['schemas']['ExternalPluginBody']
export type ExternalPluginList = components['schemas']['ExternalPluginList']
export type PluginField = components['schemas']['PluginField']
export type ActionSpec = components['schemas']['ActionSpec']
export type UIBlock = components['schemas']['UIBlock']
export type UIAction = components['schemas']['UIAction']
export type SearchHit = components['schemas']['SearchHit']
export type AlertChannelBody = components['schemas']['AlertChannelBody']
export type AlertChannelList = components['schemas']['AlertChannelList']
export type AlertChannelSettings = components['schemas']['AlertChannelSettings']
export type AlertIncidentBody = components['schemas']['AlertIncidentBody']
export type AlertIncidentList = components['schemas']['AlertIncidentList']
export type AlertLink = components['schemas']['AlertLink']
export type AlertMuteBody = components['schemas']['AlertMuteBody']
export type AlertPreview = components['schemas']['AlertPreview']
export type AlertReading = components['schemas']['AlertReading']
export type AlertRuleBody = components['schemas']['AlertRuleBody']
export type AlertRuleConfig = components['schemas']['AlertRuleConfig']
export type AlertRuleSettings = components['schemas']['AlertRuleSettings']
export type AlertRuleTest = components['schemas']['AlertRuleTest']
export type AlertSettingsBody = components['schemas']['AlertSettingsBody']
export type AlertSettingsRequest = components['schemas']['AlertSettingsRequest']
export type AlertSignalBody = components['schemas']['AlertSignalBody']
export type AlertSignalList = components['schemas']['AlertSignalList']
export type AlertSourceBody = components['schemas']['AlertSourceBody']
export type AlertTestReport = components['schemas']['AlertTestReport']
export type StarterRuleBody = components['schemas']['StarterRuleBody']
export type QuietHoursBody = components['schemas']['QuietHoursBody']
export type ProbeAssertions = components['schemas']['ProbeAssertions']

const DEFAULT_SERVER_URL = 'http://127.0.0.1:8080'
const TIMEOUT_MS = 4000
/** For what makes the API send mail: it waits for the mail server for up to 20 seconds. */
export const MAIL_TIMEOUT_MS = 30_000
/** For a probe: the API gives the service up to 10 seconds to answer. */
export const PROBE_TIMEOUT_MS = 15_000
/** For what makes the API ask a connector's system: it waits for up to 20 seconds. */
export const CONNECTOR_TIMEOUT_MS = 28_000

/**
 * What the API has to know about the visitor when a page is rendered for them. Without the
 * proxy and Cloudflare headers it would see the web server as the client, and could not
 * tell the public internet from the tailnet.
 */
const FORWARDED_HEADERS = [
  'cookie',
  'traceparent',
  'tracestate',
  'x-forwarded-for',
  'x-forwarded-proto',
  'cdn-loop',
]
const FORWARDED_PREFIX = 'cf-'

export function forwardedHeaders(incoming: Headers): Headers {
  const headers = new Headers()

  incoming.forEach((value, name) => {
    if (FORWARDED_HEADERS.includes(name) || name.startsWith(FORWARDED_PREFIX)) {
      headers.set(name, value)
    }
  })

  return headers
}

/** Where the API is: beside the page in a browser, at ARK_API_URL on the server. */
export function apiBaseUrl(): string {
  if (typeof window !== 'undefined') {
    return window.location.origin
  }

  return (process.env.ARK_API_URL || DEFAULT_SERVER_URL).replace(/\/+$/, '')
}

/** A client for the browser. */
export function createBrowserClient(timeout = TIMEOUT_MS): ApiClient {
  return createClient<paths>({
    baseUrl: apiBaseUrl(),
    fetch: (outgoing) => fetch(new Request(outgoing, { signal: AbortSignal.timeout(timeout) })),
  })
}

/** A client for a loader or an action, which asks on behalf of the visitor. */
export function createServerClient(
  request: Request,
  fetch: (request: Request) => Promise<Response> = globalThis.fetch,
): ApiClient {
  return createClient<paths>({
    baseUrl: apiBaseUrl(),
    headers: forwardedHeaders(request.headers),
    fetch: (outgoing) =>
      fetch(
        new Request(outgoing, {
          signal: AbortSignal.any([request.signal, AbortSignal.timeout(TIMEOUT_MS)]),
        }),
      ),
  })
}

/**
 * The health report, or null when the API cannot be reached or answers with something
 * else. A degraded API answers 503 with a report, which counts as an answer.
 */
export async function fetchHealth(client: ApiClient): Promise<HealthReport | null> {
  try {
    const { data, error } = await client.GET('/api/v1/health')
    const report = data ?? error

    return isHealthReport(report) ? report : null
  } catch {
    return null
  }
}

export async function fetchMeta(client: ApiClient): Promise<MetaReport | null> {
  try {
    const { data } = await client.GET('/api/v1/meta')

    return data ?? null
  } catch {
    return null
  }
}

export type SessionState =
  { state: 'signed-in'; me: MeReport } | { state: 'signed-out' } | { state: 'unavailable' }

/**
 * Who is signed in. Only a clear 401 counts as nobody: an API that fails must not look like a
 * visitor who has to sign in again.
 */
export async function fetchSession(client: ApiClient): Promise<SessionState> {
  try {
    const { data, response } = await client.GET('/api/v1/auth/me')

    if (data) {
      return { state: 'signed-in', me: data }
    }

    return { state: response.status === 401 ? 'signed-out' : 'unavailable' }
  } catch {
    return { state: 'unavailable' }
  }
}

/** A proxy in between answers 502 and 503 too, with a page of its own. */
function isHealthReport(value: unknown): value is HealthReport {
  return typeof value === 'object' && value !== null && 'database' in value && 'timestamp' in value
}
