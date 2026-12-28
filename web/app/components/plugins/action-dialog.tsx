import { useEffect, useRef, useState, type FormEvent } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type ActionSpec,
  type UIAction,
} from '~/api/client'
import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import { useApi } from '~/lib/use-api'

/** Something that was asked for, with what the plugin says about the action. */
export interface Wish extends UIAction {
  spec: ActionSpec | undefined
}

/** Whether to ask before it is done. */
export const needsQuestion = ({ confirm, spec }: Wish): boolean =>
  !!confirm || (spec?.requires_confirm ?? false) || (spec?.dangerous ?? false)

/** Has a plugin do things to a connector, one at a time. */
export function usePluginAction(connector: string, onDone: () => void) {
  const { busy, run } = useApi()

  async function act({ action, params }: UIAction, confirmed: boolean): Promise<Message | null> {
    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/connectors/{id}/actions/{action}', {
        params: { path: { id: connector, action } },
        body: { params: params ?? {}, confirmed },
      }),
    )

    if (!outcome) {
      return null
    }

    // Also after a failure: without an answer in time, it may have been done all the same.
    onDone()

    if (!outcome.ok) {
      return { kind: 'failed', text: outcome.message }
    }

    return {
      kind: 'done',
      text: outcome.data.message || (outcome.data.pending ? 'It was started.' : 'Done.'),
    }
  }

  return { busy, act }
}

interface ActionDialogProps {
  wish: Wish
  busy: boolean
  /** Does it, and says how it went. */
  onConfirm: () => Promise<Message | null>
  onClose: () => void
}

/** Asks before a plugin does something. */
export function PluginActionDialog({ wish, busy, onConfirm, onClose }: ActionDialogProps) {
  const [message, setMessage] = useState<Message | null>(null)
  const cancel = useRef<HTMLButtonElement>(null)
  const { label, confirm, spec } = wish
  const danger = spec?.dangerous ?? false
  const done = message?.kind === 'done'

  // A key that is held a little too long must not confirm what cannot be taken back.
  useEffect(() => {
    if (danger) {
      cancel.current?.focus()
    }
  }, [danger])

  async function submit(event: FormEvent) {
    event.preventDefault()

    if (!busy && !done) {
      setMessage(null)
      setMessage(await onConfirm())
    }
  }

  return (
    <Dialog title={`${label}?`} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <p className="max-w-prose text-sm text-muted-foreground">
          {confirm || spec?.description || 'This cannot be taken back.'}
        </p>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          {!done && (
            <button
              type="submit"
              className={`lein-button ${danger ? 'lein-button-danger' : 'lein-button-primary'}`}
              aria-busy={busy}
            >
              {label}
            </button>
          )}
          <button
            ref={cancel}
            type="button"
            className="lein-button lein-button-quiet"
            onClick={onClose}
          >
            {done ? 'Close' : 'Cancel'}
          </button>
        </div>
      </form>
    </Dialog>
  )
}
