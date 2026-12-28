import { useState } from 'react'

import { createBrowserClient, type AuditBody, type AuditPage } from '~/api/client'
import { MessageNotice, type Message } from '~/components/form'
import { AUDIT_PAGE, ingressOf, summarize } from '~/lib/audit'
import { formatDateTime } from '~/lib/health'
import { useApi } from '~/lib/use-api'

export function AuditTab({ first }: { first: AuditPage | null }) {
  if (!first) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        The audit log could not be loaded. Reload the page.
      </div>
    )
  }

  // A newer first page starts the list over.
  return <AuditLog key={first.entries[0]?.id ?? 0} first={first} />
}

function AuditLog({ first }: { first: AuditPage }) {
  const { busy, run } = useApi()
  const [more, setMore] = useState<AuditBody[]>([])
  const [before, setBefore] = useState(first.next_before)
  const [message, setMessage] = useState<Message | null>(null)

  async function load() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().GET('/api/v1/audit', {
        params: { query: { limit: AUDIT_PAGE, before } },
      }),
    )

    if (outcome?.ok) {
      setMore([...more, ...outcome.data.entries])
      setBefore(outcome.data.next_before)
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <section className="lein-box grid gap-4 p-5">
      <h2 className="font-medium">Audit log</h2>
      <div className="overflow-x-auto">
        <table className="lein-table">
          <thead>
            <tr>
              <th scope="col">Time</th>
              <th scope="col">Action</th>
              <th scope="col">Who</th>
              <th scope="col">Address</th>
              <th scope="col">Way in</th>
              <th scope="col">Details</th>
            </tr>
          </thead>
          <tbody>
            {[...first.entries, ...more].map((entry) => (
              <tr key={entry.id}>
                <td className="whitespace-nowrap">{formatDateTime(entry.created_at)}</td>
                <td>
                  <code className="lein-code">{entry.action}</code>
                </td>
                <td title={entry.actor_email}>{entry.actor_name || '–'}</td>
                <td>
                  <code className="lein-code">{entry.ip_address || '–'}</code>
                </td>
                <td>
                  <span className="lein-chip">{ingressOf(entry)}</span>
                </td>
                <td className="min-w-48 break-words text-muted-foreground">
                  {summarize(entry.metadata) || '–'}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <MessageNotice message={message} />
      {before > 0 && (
        <button
          type="button"
          className="lein-button justify-self-center"
          aria-busy={busy}
          onClick={() => void load()}
        >
          Load more
        </button>
      )}
    </section>
  )
}
