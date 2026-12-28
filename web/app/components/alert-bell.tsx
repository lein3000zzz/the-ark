import { Bell } from 'lucide-react'
import { Link } from 'react-router'

import { alertLink, type AlertPrefill } from '~/lib/alert-link'

interface AlertBellProps {
  /** What the alert would be about, for people. */
  name: string
  prefill: AlertPrefill
}

/** Leads to a new alert rule about something, from where that is shown. */
export function AlertBell({ name, prefill }: AlertBellProps) {
  const label = `Alert me about ${name}`

  return (
    <Link
      to={alertLink(prefill)}
      className="lein-button lein-button-quiet lein-button-icon lein-button-small shrink-0"
      aria-label={label}
      title={label}
    >
      <Bell size={13} aria-hidden />
    </Link>
  )
}
