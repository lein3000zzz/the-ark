import type { ReactNode } from 'react'
import { Link } from 'react-router'

interface PartProps {
  title: string
  /** Something small beside the title, such as how many there are. */
  aside?: ReactNode
  children: ReactNode
}

/** One of the sections of a widget that shows more than numbers. */
export function Part({ title, aside, children }: PartProps) {
  return (
    <section className="grid grid-cols-[minmax(0,1fr)] gap-2" aria-label={title}>
      <div className="flex flex-wrap items-baseline justify-between gap-x-3 text-xs text-muted-foreground">
        <h3>{title}</h3>
        {aside}
      </div>
      {children}
    </section>
  )
}

const COLUMNS = {
  narrow: 'grid-cols-[repeat(auto-fill,minmax(min(100%,10rem),1fr))]',
  medium: 'grid-cols-[repeat(auto-fill,minmax(min(100%,14rem),1fr))]',
  wide: 'grid-cols-[repeat(auto-fill,minmax(min(100%,18rem),1fr))]',
}

interface TilesProps {
  /** How much room each of them needs. */
  size?: keyof typeof COLUMNS
  children: ReactNode
}

/** A list in as many columns as the widget has room for, however wide it is. */
export function Tiles({ size = 'medium', children }: TilesProps) {
  return <ul className={`grid gap-2 ${COLUMNS[size]}`}>{children}</ul>
}

export function Tile({ children }: { children: ReactNode }) {
  return (
    <li className="grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-1.5 rounded-(--radius) border border-border px-3 py-2 text-sm">
      {children}
    </li>
  )
}

/** Where the rest of a list is, if it is longer than what is shown. */
export function More({ shown, total, to }: { shown: number; total: number; to: string }) {
  return (
    total > shown && (
      <Link
        to={to}
        className="justify-self-start text-xs text-muted-foreground underline underline-offset-4 hover:text-foreground focus-visible:outline-2 focus-visible:outline-neon"
      >
        {total - shown} more
      </Link>
    )
  )
}

export const Nothing = ({ children }: { children: ReactNode }) => (
  <p className="text-xs text-muted-foreground">{children}</p>
)

/** For a chip about something that someone should look at, and for one that is worse. */
export const WARNING = 'border-dashed border-destructive text-destructive'
export const ALARM = 'border-destructive text-destructive'
