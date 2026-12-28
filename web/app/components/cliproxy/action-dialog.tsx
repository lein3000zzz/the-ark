import { useEffect, useRef, useState, type FormEvent } from 'react'

import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import type { Intent } from '~/lib/cliproxy-actions'

interface ActionDialogProps {
  intent: Intent
  /** Does it, and says why it did not work if it did not. */
  onConfirm: () => Promise<Message | null>
  onClose: () => void
}

/** Asks before something is done to a proxy. */
export function ActionDialog({ intent, onConfirm, onClose }: ActionDialogProps) {
  const [busy, setBusy] = useState(false)
  const [message, setMessage] = useState<Message | null>(null)
  const { label, about, question } = intent
  const cancel = useRef<HTMLButtonElement>(null)
  const danger = question?.danger ?? false

  // A key that is held a little too long must not confirm what cannot be taken back.
  useEffect(() => {
    if (danger) {
      cancel.current?.focus()
    }
  }, [danger])

  async function submit(event: FormEvent) {
    event.preventDefault()

    if (busy) {
      return
    }

    setBusy(true)
    setMessage(null)
    setMessage(await onConfirm())
    setBusy(false)
  }

  return (
    <Dialog title={about ? `${label}: ${about}?` : `${label}?`} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <p className="max-w-prose text-sm text-muted-foreground">{question?.text}</p>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="submit"
            className={`lein-button ${danger ? 'lein-button-danger' : 'lein-button-primary'}`}
            aria-busy={busy}
          >
            {label}
          </button>
          <button
            ref={cancel}
            type="button"
            className="lein-button lein-button-quiet"
            onClick={onClose}
          >
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  )
}
