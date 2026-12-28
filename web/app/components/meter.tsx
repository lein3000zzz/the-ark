import { useId } from 'react'

import { formatPercent } from '~/lib/units'

interface MeterProps {
  label: string
  percent: number
  /** The amounts behind the percentage. */
  detail?: string
  /** What the percentage is of, such as left. How much is used goes without saying. */
  of?: string
  /** What tells it from others with the same label, for those who cannot see what is around it. */
  name?: string
  /** Whether someone should look at it. */
  alarm?: boolean
}

/** How much of something is used, or left, as a bar and in words. */
export function Meter({ label, percent, detail, of, name, alarm = false }: MeterProps) {
  const id = useId()

  return (
    <div className="grid gap-1.5 text-sm">
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span id={id} className="text-muted-foreground">
          {label}
        </span>
        <span className={`tabular-nums ${alarm ? 'text-destructive' : ''}`}>
          {formatPercent(percent)}
          {of && ` ${of}`}
          {detail && <span className="text-xs text-muted-foreground"> · {detail}</span>}
        </span>
      </div>
      <progress
        className={`lein-bar ${alarm ? 'text-destructive' : ''}`}
        aria-label={name}
        aria-labelledby={name ? undefined : id}
        max={100}
        value={clamp(percent)}
      />
    </div>
  )
}

const clamp = (percent: number) => Math.min(Math.max(percent, 0), 100)
