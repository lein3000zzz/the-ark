import { useState } from 'react'

import { CONNECTOR_TIMEOUT_MS, createBrowserClient, type ExternalPluginBody } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import { useApi } from '~/lib/use-api'

interface UninstallDialogProps {
  plugin: ExternalPluginBody
  onClose: () => void
  onDone: () => void
}

export function UninstallDialog({ plugin: { id, name }, onClose, onDone }: UninstallDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function uninstall() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).DELETE('/api/v1/plugins/external/{id}', {
        params: { path: { id } },
      }),
    )

    // Someone else may have done it already.
    if (outcome?.ok || outcome?.status === 404) {
      onDone()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={`Uninstall ${name}?`} onClose={onClose}>
      <div className="grid gap-4">
        <p className="max-w-prose text-sm text-muted-foreground">
          It is ended, and its files are deleted. Connectors, widgets and embeds that were made with
          it stay, and work again if you install it once more.
        </p>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className="lein-button lein-button-danger"
            aria-busy={busy}
            onClick={() => void uninstall()}
          >
            Uninstall
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </Dialog>
  )
}
