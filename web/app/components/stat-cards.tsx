import type { ReactNode } from 'react'

export interface Stat {
  label: string
  /** A null is something that is not known. */
  value: ReactNode
  /** The whole that the value is a part of. */
  of?: number
  /** More about it, in small. */
  detail?: ReactNode
  /** Whether someone should look at it. */
  alarm?: boolean
}

/** The most important numbers of a page, side by side. */
export function StatCards({ label: name, stats }: { label: string; stats: Stat[] }) {
  return (
    <dl
      className="grid grid-cols-2 gap-5 sm:grid-cols-3 xl:grid-flow-col xl:auto-cols-fr xl:grid-cols-none"
      aria-label={name}
    >
      {stats.map(({ label, value, of, detail, alarm }, index) => (
        // A plugin may use a label twice, and they come in their order.
        // oxlint-disable-next-line react/no-array-index-key
        <div key={`${label} ${index}`} className="lein-box flex min-w-0 flex-col p-5">
          {/* The number is seen first, but read out after what it is. */}
          <dt className="order-2 text-xs text-muted-foreground">{label}</dt>
          <dd
            className={`order-1 text-2xl break-words tabular-nums ${alarm ? 'text-destructive' : ''}`}
          >
            {value ?? '–'}
            {of !== undefined && <span className="text-base text-muted-foreground"> / {of}</span>}
          </dd>
          {detail && <dd className="order-3 mt-1 text-xs text-muted-foreground">{detail}</dd>}
        </div>
      ))}
    </dl>
  )
}
