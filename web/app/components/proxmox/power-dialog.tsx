import { useEffect, useRef, useState, type FormEvent } from 'react'

import { CONNECTOR_TIMEOUT_MS, createBrowserClient } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { Field, MessageNotice, type Message } from '~/components/form'
import { isDestructive, TYPE_LABELS, type PowerAction, type ProxmoxGuest } from '~/lib/proxmox'
import { useApi } from '~/lib/use-api'

import { ACTIONS } from './guests'

const EFFECTS: Record<PowerAction, string> = {
  start: 'It boots, and takes the memory and the processor time it is set up for.',
  reboot: 'It shuts down in an orderly way and starts again. What it serves is gone for a while.',
  shutdown: 'It is asked to turn itself off, and stays off until someone starts it.',
  stop: 'It is turned off at once, as if the plug was pulled. What it has not saved is lost.',
}

interface PowerDialogProps {
  connector: string
  guest: ProxmoxGuest
  action: PowerAction
  onClose: () => void
  /** Gets what was started, or why nothing was if the dialog is gone by then. */
  onResult: (message: Message) => void
}

/** Asks before something is done to a guest. What turns it off needs its name typed. */
export function PowerDialog({ connector, guest, action, onClose, onResult }: PowerDialogProps) {
  const { busy, run } = useApi()
  const [typed, setTyped] = useState('')
  const [message, setMessage] = useState<Message | null>(null)
  const gone = useRef(false)
  const { label } = ACTIONS[action]
  const destructive = isDestructive(action)
  const locked = destructive && typed !== guest.name

  useEffect(() => {
    gone.current = false

    return () => {
      gone.current = true
    }
  }, [])

  async function submit(event: FormEvent) {
    event.preventDefault()

    // Enter submits a form even when its button is disabled in some other way.
    if (locked) {
      return
    }

    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/connectors/{id}/proxmox/power', {
        params: { path: { id: connector } },
        body: {
          node: guest.node,
          kind: guest.type,
          vmid: guest.vmid,
          action,
          ...(destructive && { confirm_name: typed }),
        },
      }),
    )

    if (outcome?.ok) {
      onResult({
        kind: 'done',
        text: `${label} ${guest.name}: Proxmox has accepted this as ${outcome.data.upid}.`,
      })
      onClose()
    } else if (outcome) {
      const text =
        outcome.status === 0
          ? 'There was no answer. It may have been done all the same: look at the state of the guest before you try again.'
          : outcome.message

      // Closing the dialog did not take the command back.
      if (gone.current) {
        onResult({ kind: 'failed', text: `${label} ${guest.name}: ${text}` })
      } else {
        setMessage({ kind: 'failed', text })
      }
    }
  }

  return (
    <Dialog title={`${label} ${guest.name}?`} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <p className="text-sm text-muted-foreground">
          {TYPE_LABELS[guest.type]} {guest.vmid} on {guest.node}. {EFFECTS[action]}
        </p>
        {destructive && (
          <Field
            label={`Type ${guest.name} to confirm`}
            name="confirm_name"
            value={typed}
            onChange={({ target }) => setTyped(target.value)}
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            required
          />
        )}
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="submit"
            className={`lein-button ${destructive ? 'lein-button-danger' : 'lein-button-primary'}`}
            aria-busy={busy}
            disabled={locked}
          >
            {label}
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  )
}
