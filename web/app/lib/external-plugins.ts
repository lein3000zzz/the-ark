import type { ApiClient, ExternalPluginBody, ExternalPluginList } from '~/api/client'
import { attempt } from '~/api/attempt'

export type PluginPermission = ExternalPluginBody['requested_permissions'][number]
export type ExternalStatus = ExternalPluginBody['status']

/** A bundle can be 50 MB, over a line that is not fast. */
export const UPLOAD_TIMEOUT_MS = 5 * 60_000

export const PERMISSIONS: Record<PluginPermission, { title: string; text: string }> = {
  'network:outbound': {
    title: 'Connect to the internet',
    text: 'It can send what it reads anywhere. The system cannot tell the internet from your own network, so this allows both.',
  },
  'network:private': {
    title: 'Connect to your own network',
    text: 'It can reach other machines at home and on the tailnet, and this server. The system cannot keep it from the internet either.',
  },
  'secrets:read': {
    title: 'Get credentials',
    text: 'It gets the credentials that you enter for its own connectors and channels, and those of nothing else.',
  },
  'actions:execute': {
    title: 'Do things',
    text: 'It can change something in the systems it connects to, such as restarting a machine. Every action goes into the audit log.',
  },
  'embeds:public': {
    title: 'Show something to strangers',
    text: 'It decides what is on its embeds and badges. Addresses and the names of machines are taken out of that.',
  },
}

export const STATUSES: Record<
  ExternalStatus,
  { label: string; tone: 'good' | 'quiet' | 'waiting' | 'bad' }
> = {
  running: { label: 'Running', tone: 'good' },
  stopped: { label: 'Stopped', tone: 'quiet' },
  pending_approval: { label: 'Pending approval', tone: 'waiting' },
  crashed: { label: 'Crashed', tone: 'bad' },
  checksum_mismatch: { label: 'Checksum mismatch', tone: 'bad' },
  signature_invalid: { label: 'Signature invalid', tone: 'bad' },
}

export const CATEGORIES: Record<ExternalPluginBody['category'], string> = {
  connector: 'Connector',
  alert_channel: 'Alert channel',
  widget: 'Widget',
}

/** Whether someone has to look at what a plugin asks for before it can run. */
export const needsApproval = ({ status }: ExternalPluginBody): boolean =>
  status === 'pending_approval'

/** What it asks for and was not allowed yet. */
export const missingPermissions = ({
  requested_permissions,
  approved_permissions,
}: ExternalPluginBody): PluginPermission[] =>
  requested_permissions.filter((permission) => !approved_permissions.includes(permission))

/** Whether it runs, or would run, without being locked in. */
export const isUnsandboxed = (
  { status, sandboxed, allow_unsandboxed }: ExternalPluginBody,
  { sandbox_available }: ExternalPluginList['host'],
): boolean => (status === 'running' ? !sandboxed : allow_unsandboxed && !sandbox_available)

export async function fetchExternalPlugins(client: ApiClient): Promise<ExternalPluginList | null> {
  const outcome = await attempt(client.GET('/api/v1/plugins/external'))

  return outcome.ok ? outcome.data : null
}

/** What a look at the directory has brought, in words. */
export function scanSummary(
  added: string[],
  updated: string[],
  problems: { id: string; reason: string }[],
): string {
  const parts = [
    added.length > 0 && `New: ${added.join(', ')}.`,
    updated.length > 0 && `Updated: ${updated.join(', ')}.`,
    ...problems.map(({ id, reason }) => `${id}: ${reason}`),
  ].filter(Boolean)

  return parts.join(' ') || 'There is nothing new in the directory.'
}
