import type { LucideIcon } from 'lucide-react'

import { isRunning, type Intent, type ProxyActions } from '~/lib/cliproxy-actions'

interface ActionButtonProps {
  actions: ProxyActions
  intent: Intent
  icon?: LucideIcon
}

/** Does something with the proxy, or asks first if that is called for. */
export function ActionButton({ actions, intent, icon: Icon }: ActionButtonProps) {
  const { label, about, question } = intent

  return (
    <button
      type="button"
      className={`lein-button lein-button-small ${question?.danger ? 'lein-button-danger' : ''}`}
      aria-label={about ? `${label}: ${about}` : undefined}
      aria-busy={isRunning(actions, intent)}
      // Not disabled, which would take the focus away from the one that was pressed.
      aria-disabled={actions.running !== null}
      onClick={() => {
        if (!actions.running) {
          void actions.act(intent)
        }
      }}
    >
      {Icon && <Icon size={13} aria-hidden />}
      {label}
    </button>
  )
}

/** Why there are no buttons that change something. */
export function ReadOnlyChip({ reason }: { reason: string | null }) {
  return (
    reason && (
      <span className="lein-chip" title={reason}>
        Read-only<span className="sr-only">: {reason}</span>
      </span>
    )
  )
}
