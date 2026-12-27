import type { ReactNode } from 'react'

import { STATUS_LABELS, type Status } from '~/lib/status'

const CLASSES: Record<Status, string> = {
  unknown: '',
  ok: 'lein-chip-strong lein-chip-live',
  degraded: 'border-dashed border-destructive text-destructive',
  error: 'border-destructive text-destructive',
}

/** How a service or a connector is doing. */
export function StateChip({ status, children }: { status: Status; children?: ReactNode }) {
  return (
    <span className={`lein-chip shrink-0 ${CLASSES[status]}`}>
      {STATUS_LABELS[status]}
      {children}
    </span>
  )
}
