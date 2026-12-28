import { useState, type ReactNode } from 'react'

import { createBrowserClient, type AlertRuleBody } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import { SEVERITY_LABELS } from '~/lib/alert-words'
import { useApi } from '~/lib/use-api'

const SEVERITY_CLASSES: Record<AlertRuleBody['severity'], string> = {
  warning: 'border-dashed border-destructive text-destructive',
  critical: 'border-destructive text-destructive',
}

interface SeverityChipProps {
  severity: AlertRuleBody['severity']
  /** For what is over or only might be. The word says it, without the colour. */
  quiet?: boolean
}

export function SeverityChip({ severity, quiet = false }: SeverityChipProps) {
  return (
    <span className={`lein-chip shrink-0 ${quiet ? '' : SEVERITY_CLASSES[severity]}`}>
      {SEVERITY_LABELS[severity]}
    </span>
  )
}

/** In place of something that could not be loaded. */
export function LoadFailure({ what, onRetry }: { what: string; onRetry: () => void }) {
  return (
    <div className="lein-notice lein-notice-danger" role="alert">
      <b>{what} could not be loaded</b>
      <span>
        <button type="button" className="lein-button lein-button-small mt-2" onClick={onRetry}>
          Try again
        </button>
      </span>
    </div>
  )
}

export function Failure({ text }: { text: string | null }) {
  return text ? (
    <p className="text-xs break-words text-destructive" role="alert">
      {text}
    </p>
  ) : null
}

interface IconActionProps {
  label: string
  busy?: boolean
  onClick: () => void
  children: ReactNode
}

export function IconAction({ label, busy, onClick, children }: IconActionProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-quiet lein-button-icon lein-button-small"
      aria-label={label}
      title={label}
      aria-busy={busy}
      onClick={onClick}
    >
      {children}
    </button>
  )
}

interface ToggleProps {
  /** What is turned on, for those who cannot see where the switch is. */
  label: string
  checked: boolean
  busy: boolean
  onToggle: () => void
}

/** A switch that does something at once. */
export function Toggle({ label, checked, busy, onToggle }: ToggleProps) {
  return (
    <input
      type="checkbox"
      // A checkbox says by itself whether it is on, and must not say it twice.
      // oxlint-disable-next-line jsx-a11y/role-has-required-aria-props
      role="switch"
      className="lein-switch"
      aria-label={label}
      checked={checked}
      aria-busy={busy}
      onChange={onToggle}
    />
  )
}

const DELETES = {
  rule: {
    path: '/api/v1/alerts/rules/{id}',
    text: 'goes away. What it has said so far stays in the history.',
  },
  channel: {
    path: '/api/v1/alerts/channels/{id}',
    text: 'goes away. Rules that are for this channel alone go to every channel from then on.',
  },
} as const

interface DeleteDialogProps {
  what: keyof typeof DELETES
  id: string
  name: string
  onClose: () => void
  onDone: () => void
}

export function DeleteDialog({ what, id, name, onClose, onDone }: DeleteDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const { path, text } = DELETES[what]

  async function remove() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().DELETE(path, { params: { path: { id } } }),
    )

    // Someone else may have deleted it already.
    if (outcome?.ok || outcome?.status === 404) {
      onDone()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={`Delete ${what}`} onClose={onClose}>
      <div className="grid gap-4">
        <p className="text-sm break-words">
          <b className="font-medium">{name}</b> {text}
        </p>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className="lein-button lein-button-danger"
            aria-busy={busy}
            onClick={() => void remove()}
          >
            Delete
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </Dialog>
  )
}
