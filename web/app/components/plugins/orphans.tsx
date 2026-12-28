import { useState } from 'react'
import { useRevalidator } from 'react-router'

import { createBrowserClient, type ConnectorBody } from '~/api/client'
import { DeleteButton } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import { useApi } from '~/lib/use-api'

/** Connectors whose plugin is not there. They can wait for it, or be deleted. */
export function Orphans({ connectors }: { connectors: ConnectorBody[] }) {
  return (
    <div className="grid max-w-2xl gap-6">
      <h1 className="text-2xl font-medium">A plugin that is not there</h1>
      {connectors.length === 0 && (
        <p className="text-sm text-muted-foreground">
          It was turned off or uninstalled. Settings, Plugins says more.
        </p>
      )}
      {connectors.length > 0 && (
        <div className="lein-notice">
          <b>Nothing can be read from these connectors</b>
          Their settings and credentials are kept, and work again once the plugin is back.
        </div>
      )}
      <ul className="grid gap-3">
        {connectors.map((connector) => (
          <li
            key={connector.id}
            className="lein-box flex flex-wrap items-center justify-between gap-3 p-4"
          >
            <Orphan connector={connector} />
          </li>
        ))}
      </ul>
    </div>
  )
}

function Orphan({ connector: { id, name } }: { connector: ConnectorBody }) {
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [asked, setAsked] = useState(false)
  const [message, setMessage] = useState<Message | null>(null)

  async function remove() {
    const outcome = await run(() =>
      createBrowserClient().DELETE('/api/v1/connectors/{id}', { params: { path: { id } } }),
    )

    // Someone else may have deleted it already.
    if (outcome?.ok || outcome?.status === 404) {
      void revalidate()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <>
      <h2 className="min-w-0 truncate text-sm font-medium">{name}</h2>
      <DeleteButton
        what="connector"
        busy={busy}
        asked={asked}
        onAsk={() => setAsked(true)}
        onDelete={() => void remove()}
      />
      <MessageNotice message={message} />
    </>
  )
}
