import { ChartLine, Pencil, RefreshCw } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'

import { createBrowserClient, PROBE_TIMEOUT_MS, type BookmarkBody } from '~/api/client'
import { Sparkline } from '~/components/charts/sparkline'
import { describeCertificate, formatUptime, LOW_UPTIME } from '~/lib/service-status'
import { webAddress } from '~/lib/links'
import { useApi } from '~/lib/use-api'
import { useLiveState } from '~/lib/use-events'
import type { DisplaySettings } from '~/lib/widget-config'

import { ALARM, WARNING } from './parts'

/** What a bookmark needs, whether it is a card or a row of the status board. */
export interface BookmarkProps {
  bookmark: BookmarkBody
  settings: DisplaySettings['bookmarks']
  /** The time in milliseconds. */
  now: number
  onEdit: () => void
  onHistory: () => void
  onProbed: () => void
  /** More buttons: those to move it while the overview is rearranged, or else its bell. */
  children: ReactNode
}

/** Looks whether a service is up when someone asks for it. */
export function useProbe(id: string, onProbed: () => void) {
  const live = useLiveState()
  const { busy, run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)

  async function probe() {
    const outcome = await run(() =>
      createBrowserClient(PROBE_TIMEOUT_MS).POST('/api/v1/bookmarks/{id}/probe', {
        params: { path: { id } },
      }),
    )

    setFailure(outcome && !outcome.ok ? outcome.message : null)

    // The result comes with the live events, as that of every other probe does.
    if (outcome?.ok && live !== 'live') {
      onProbed()
    }
  }

  return { busy, failure, probe }
}

export const isProbed = ({ probe }: BookmarkBody): boolean => probe.type !== 'none'

interface ButtonsProps extends Pick<
  BookmarkProps,
  'bookmark' | 'onEdit' | 'onHistory' | 'children'
> {
  busy: boolean
  onProbe: () => void
}

export function Buttons({ bookmark, busy, onProbe, onEdit, onHistory, children }: ButtonsProps) {
  const { title } = bookmark

  return (
    <>
      {children}
      {isProbed(bookmark) && (
        <>
          <IconButton label={`Check ${title} now`} busy={busy} onClick={onProbe}>
            <RefreshCw size={13} aria-hidden />
          </IconButton>
          <IconButton label={`Latency of ${title} over time`} onClick={onHistory}>
            <ChartLine size={13} aria-hidden />
          </IconButton>
        </>
      )}
      <IconButton label={`Edit ${title}`} onClick={onEdit}>
        <Pencil size={13} aria-hidden />
      </IconButton>
    </>
  )
}

/** Why a service is not well. What was expected of its answer is most often the reason already. */
export function Reason({ last }: { last: BookmarkBody['last'] }) {
  const reasons = new Set([last?.reason, last?.assertion_error].filter(Boolean))

  return [...reasons].map((reason) => (
    <p key={reason} className="text-xs break-words text-destructive">
      {reason}
    </p>
  ))
}

/** The latency of the last checks, once there are two of them. */
export function Checks({ recent }: { recent: BookmarkBody['recent'] }) {
  const line = useMemo(
    () => ({
      times: recent.map(({ at }) => Date.parse(at) / 1000),
      values: recent.map(({ latency_ms }) => latency_ms),
    }),
    [recent],
  )

  return (
    line.times.length > 1 && (
      <Sparkline data={line} label={`Latency of the last ${line.times.length} checks`} />
    )
  )
}

/** How much of the last day a service was up. */
export function Uptime({ percent }: { percent: number }) {
  return (
    <span
      className={`tabular-nums ${percent < LOW_UPTIME ? 'text-destructive' : 'text-foreground'}`}
      title="Uptime of the last 24 hours"
    >
      {formatUptime(percent)}
      <span className="sr-only"> up in the last 24 hours</span>
    </span>
  )
}

const LOOKS = { ok: '', soon: WARNING, expired: ALARM }

/** How long the certificate of a service is still good for. */
export function CertificateChip({ expires, now }: { expires: string | undefined; now: number }) {
  const certificate = describeCertificate(expires, now)

  return (
    certificate && (
      <span
        className={`lein-chip shrink-0 whitespace-nowrap ${LOOKS[certificate.state]}`}
        title={`The certificate ${certificate.state === 'expired' ? 'ended' : 'ends'} on ${expires?.slice(0, 10)}`}
      >
        {certificate.label}
      </span>
    )
  )
}

export function Icon({ icon, title }: { icon: string; title: string }) {
  const picture = webAddress(icon)

  return (
    <span className="grid size-8 shrink-0 place-items-center overflow-hidden text-lg" aria-hidden>
      {picture ? (
        <img src={picture} alt="" className="size-7 object-contain" referrerPolicy="no-referrer" />
      ) : (
        <span className="max-w-full truncate">{icon || title.slice(0, 1).toUpperCase()}</span>
      )}
    </span>
  )
}

interface IconButtonProps {
  label: string
  busy?: boolean
  /** Shown as not possible now. It keeps the focus, which a disabled button would lose. */
  disabled?: boolean
  /** A name to find the button by, for giving the focus back to it. */
  control?: string
  onClick: () => void
  children: ReactNode
}

export function IconButton({ label, busy, disabled, control, onClick, children }: IconButtonProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-quiet lein-button-icon lein-button-small"
      aria-label={label}
      title={label}
      aria-busy={busy}
      aria-disabled={disabled}
      data-control={control}
      onClick={onClick}
    >
      {!busy && children}
    </button>
  )
}
