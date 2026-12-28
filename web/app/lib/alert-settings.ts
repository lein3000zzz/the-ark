import type { AlertSettingsBody, AlertSettingsRequest, QuietHoursBody } from '~/api/client'

/** What the API needs to keep the settings as they are, apart from some of them. */
export const settingsRequest = (
  saved: AlertSettingsBody,
  changes: Partial<AlertSettingsRequest>,
): AlertSettingsRequest => ({
  quiet_hours: saved.quiet_hours,
  heartbeat_enabled: saved.heartbeat_enabled,
  heartbeat_interval_sec: saved.heartbeat_interval_sec,
  ...changes,
})

/** Whether nobody has chosen a time zone yet, as far as one can tell. */
const isUntouched = ({ enabled, timezone }: QuietHoursBody): boolean =>
  !enabled && timezone === 'UTC'

/** The time zone to begin with: that of the browser, unless there is one already. */
export const zoneFor = (quiet: QuietHoursBody, own: string): string =>
  isUntouched(quiet) && own ? own : quiet.timezone

/** What to choose from. Browsers leave out UTC, and may not know a name that is saved. */
export const zoneChoices = (known: string[], ...others: string[]): string[] =>
  [...new Set(['UTC', ...known, ...others])].toSorted((a, b) => a.localeCompare(b, 'en'))
