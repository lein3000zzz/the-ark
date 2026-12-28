import { Bell } from 'lucide-react'
import type { ReactNode } from 'react'
import { NavLink } from 'react-router'

import { useFiring } from '~/lib/firing'

/** More than this is a lot, however many it is. */
const MOST = 99

interface NavItemProps {
  to: string
  title: string
  icon: ReactNode
  /** What it is called instead of its title, for a badge that says nothing by itself. */
  label?: string
  badge?: ReactNode
}

export function NavItem({ to, title, icon, label, badge }: NavItemProps) {
  return (
    <NavLink
      to={to}
      end
      aria-label={label}
      className={({ isActive }) =>
        `flex shrink-0 items-center gap-3 border-l-2 px-3 py-2 text-sm hover:text-foreground focus-visible:outline-2 focus-visible:outline-neon ${
          isActive ? 'border-neon text-foreground' : 'border-transparent text-muted-foreground'
        }`
      }
    >
      {icon}
      {title}
      {badge}
    </NavLink>
  )
}

/** Leads to the alerts, and says how many are firing. */
export function AlertsNavItem({ firing: loaded }: { firing: number | null }) {
  const firing = useFiring(loaded)
  const icon = <Bell size={16} aria-hidden />

  return firing ? (
    <NavItem
      to="/alerts"
      title="Alerts"
      icon={icon}
      label={`Alerts, ${firing} firing`}
      badge={
        // As high as the text, so that the entry does not grow with it.
        <span className="lein-chip -my-1 border-destructive text-destructive tabular-nums md:ml-auto">
          {firing > MOST ? `${MOST}+` : firing}
        </span>
      }
    />
  ) : (
    <NavItem to="/alerts" title="Alerts" icon={icon} />
  )
}
