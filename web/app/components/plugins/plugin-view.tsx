import { useState } from 'react'

import type { ActionSpec, UIAction } from '~/api/client'
import { MessageNotice, type Message } from '~/components/form'
import { usePluginView } from '~/lib/use-plugin-view'

import { needsQuestion, PluginActionDialog, usePluginAction, type Wish } from './action-dialog'
import { BlockRenderer } from './block-renderer'

const NO_ACTIONS: ActionSpec[] = []

interface PluginViewProps {
  connector: string
  /** When the connector was read last. What the plugin makes of it is loaded again then. */
  readAt: string | undefined
  /** The ID of the widget that this is in, or nothing for the page of the connector. */
  widget?: string
  actions?: ActionSpec[]
}

/** What a plugin shows of a connector, with the buttons that it describes. */
export function PluginView({ connector, readAt, widget, actions = NO_ACTIONS }: PluginViewProps) {
  const { view, failed, retry } = usePluginView(connector, readAt, widget)
  const { busy, act } = usePluginAction(connector, retry)
  const [wish, setWish] = useState<Wish | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  async function onAction(action: UIAction) {
    const wanted = { ...action, spec: actions.find(({ name }) => name === action.action) }

    setMessage(null)

    if (needsQuestion(wanted)) {
      setWish(wanted)
    } else {
      setMessage(await act(wanted, false))
    }
  }

  if (!view) {
    return failed ? (
      <div className="lein-notice lein-notice-danger" role="alert">
        <b>This could not be loaded</b>
        <span>
          <button type="button" className="lein-button lein-button-small mt-2" onClick={retry}>
            Try again
          </button>
        </span>
      </div>
    ) : (
      <div className="lein-placeholder h-20" aria-busy aria-label="Loading" />
    )
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
      {view.blocks.length > 0 ? (
        <BlockRenderer
          blocks={view.blocks}
          compact={widget !== undefined}
          busy={busy}
          onAction={(action) => void onAction(action)}
        />
      ) : (
        <p className="text-sm text-muted-foreground">
          {view.supported
            ? 'There is nothing to show yet.'
            : 'This plugin does not say how to show what it reads.'}
        </p>
      )}
      <MessageNotice message={message} />
      {wish && (
        <PluginActionDialog
          wish={wish}
          busy={busy}
          onConfirm={() => act(wish, true)}
          onClose={() => setWish(null)}
        />
      )}
    </div>
  )
}
