import { PlugZap, Plus, RefreshCw, Settings2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useNavigate, useNavigation } from 'react-router'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type ConnectorBody,
  type SnapshotBody,
} from '~/api/client'
import { AlertBell } from '~/components/alert-bell'
import { Choice } from '~/components/choice'
import { MessageNotice, type Message } from '~/components/form'
import { StateChip } from '~/components/state-chip'
import { connectorPath, type ConnectorPageData } from '~/lib/connector-page'
import { formatDateTime, formatTime } from '~/lib/health'
import { pagePath } from '~/lib/plugins'
import { useApi } from '~/lib/use-api'
import { useConnectorPage } from '~/lib/use-connector-page'

import { ConnectorDialog, type ConnectorForm } from './connector-dialog'
import { TestDialog } from './test-dialog'

interface ConnectorPageProps {
  loaded: ConnectorPageData
  title: string
  summary: string
  form: ConnectorForm
  /** What to enter and where to get it, for someone who has connected nothing yet. */
  intro: ReactNode
  /** What the connector said when it last answered, and how to load it again. */
  children: (connector: ConnectorBody, snapshot: SnapshotBody, reload: () => void) => ReactNode
}

/** What is open. All but the first is about one connector, and closes when another is shown. */
type Open = { what: 'add' } | { what: 'edit' | 'test'; id: string } | null

/** A page for the connectors of one kind, of which it shows one at a time. */
export function ConnectorPage({
  loaded,
  title,
  summary,
  form,
  intro,
  children,
}: ConnectorPageProps) {
  const navigate = useNavigate()
  const { state } = useNavigation()
  const { connectors, connector, shown, failed, reload } = useConnectorPage(loaded, form.kind)
  const [open, setOpen] = useState<Open>(null)
  const { kind, noun } = form
  const about = open && open.what !== 'add' && open.id === connector?.id ? connector : null

  function saved(id: string | null) {
    // A new one is opened, and after one is deleted the first of the others.
    if (id && id === connector?.id) {
      void reload()
    } else {
      void navigate(id ? connectorPath(kind, id) : pagePath(kind), { preventScrollReset: true })
    }
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <header className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-medium">{title}</h1>
          <p className="mt-1 text-sm text-muted-foreground">{summary}</p>
        </div>
        {connectors && (
          <button type="button" className="lein-button" onClick={() => setOpen({ what: 'add' })}>
            <Plus size={14} aria-hidden />
            Add {noun}
          </button>
        )}
      </header>

      {!connectors && <LoadFailure what="The connectors" onRetry={() => void reload()} />}

      {connectors?.length === 0 && (
        <section className="lein-box grid max-w-2xl gap-3 p-5 text-sm">
          <h2 className="text-base font-medium">Nothing is connected yet</h2>
          {intro}
        </section>
      )}

      {connectors && connectors.length > 1 && (
        <Choice
          label={`Which ${noun}`}
          options={connectors.map(({ id, name }) => ({ id, label: name }))}
          selected={connector?.id ?? ''}
          onSelect={(id) => void navigate(connectorPath(kind, id), { preventScrollReset: true })}
        />
      )}

      {connector && (
        <div
          // Another connector starts anew: what was typed or filtered was about this one.
          key={connector.id}
          className="grid grid-cols-[minmax(0,1fr)] gap-6"
          aria-busy={state === 'loading'}
        >
          <ConnectorBar
            connector={connector}
            onOpen={(what) => setOpen({ what, id: connector.id })}
            onPolled={() => void reload()}
          />
          {failed && !shown ? (
            <LoadFailure what="What it said" onRetry={() => void reload()} />
          ) : (
            <ConnectorState connector={connector} shown={shown} />
          )}
          {shown && children(connector, shown, () => void reload())}
        </div>
      )}

      {about && open?.what === 'test' && (
        <TestDialog
          key={`${open.what} ${about.id}`}
          connector={about}
          onClose={() => setOpen(null)}
        />
      )}
      {about && open?.what === 'edit' && (
        <ConnectorDialog
          key={`${open.what} ${about.id}`}
          form={form}
          connector={about}
          snapshot={shown}
          onClose={() => setOpen(null)}
          onSaved={saved}
        />
      )}
      {open?.what === 'add' && (
        <ConnectorDialog
          form={form}
          connector={null}
          onClose={() => setOpen(null)}
          onSaved={saved}
        />
      )}
    </div>
  )
}

function LoadFailure({ what, onRetry }: { what: string; onRetry: () => void }) {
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

/** The state of a connector, and what can be done with it. */
function ConnectorBar({
  connector,
  onOpen,
  onPolled,
}: {
  connector: ConnectorBody
  onOpen: (what: 'edit' | 'test') => void
  onPolled: () => void
}) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function poll() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/connectors/{id}/poll', {
        params: { path: { id: connector.id } },
      }),
    )

    if (outcome?.ok) {
      // The live events have brought it already, unless there is no connection for them.
      onPolled()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <div className="grid gap-3">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-3">
          <h2 className="min-w-0 truncate text-lg font-medium">{connector.name}</h2>
          {connector.enabled ? (
            <StateChip status={connector.last_status} />
          ) : (
            <span className="lein-chip">Paused</span>
          )}
          <span className="text-xs text-muted-foreground">
            {connector.last_polled_at
              ? `read at ${formatTime(connector.last_polled_at)}`
              : 'not read yet'}
          </span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className="lein-button lein-button-small"
            aria-busy={busy}
            onClick={() => void poll()}
          >
            <RefreshCw size={13} aria-hidden />
            Poll now
          </button>
          <button
            type="button"
            className="lein-button lein-button-small"
            onClick={() => onOpen('test')}
          >
            <PlugZap size={13} aria-hidden />
            Test connection
          </button>
          <button
            type="button"
            className="lein-button lein-button-small"
            onClick={() => onOpen('edit')}
          >
            <Settings2 size={13} aria-hidden />
            Edit
          </button>
          <AlertBell
            name={connector.name}
            prefill={{
              source_kind: 'connector',
              source_id: connector.id,
              connector_kind: connector.kind,
            }}
          />
        </div>
      </div>
      <MessageNotice message={message} />
    </div>
  )
}

/** Why there is nothing to see, or why what there is may be old. */
function ConnectorState({
  connector,
  shown,
}: {
  connector: ConnectorBody
  shown: SnapshotBody | null
}) {
  if (connector.last_status === 'error') {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        <b>It does not answer</b>
        <span className="break-words">{connector.last_error}</span>
        {shown && <span> What follows is from {formatDateTime(shown.recorded_at)}.</span>}
      </div>
    )
  }

  if (shown) {
    return null
  }

  return connector.enabled ? (
    <div className="lein-placeholder h-40" aria-busy aria-label="Waiting for the first answer" />
  ) : (
    <div className="lein-notice">
      <b>This connector is paused</b>
      Nothing was read from it yet. Poll it now, or let it be read from regularly.
    </div>
  )
}
