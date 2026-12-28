import type { ConnectorBody } from '~/api/client'

export type Status = ConnectorBody['last_status']

/** How something is doing, in words. The colour only repeats it. */
export const STATUS_LABELS: Record<Status, string> = {
  unknown: 'Unknown',
  ok: 'Up',
  degraded: 'Degraded',
  error: 'Down',
}
