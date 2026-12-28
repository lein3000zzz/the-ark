import { useCallback, useEffect, useState } from 'react'

import { attempt, type Outcome } from '~/api/attempt'
import { CONNECTOR_TIMEOUT_MS, createBrowserClient, type ConnectorBody } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { formatLatency } from '~/lib/health'

interface TestReport {
  ok: boolean
  message?: string
  latency_ms?: number
  error?: string
}

/** Tries a connector's saved settings, and says what answered or why nothing did. */
export function TestDialog({
  connector: { id, name },
  onClose,
}: {
  connector: ConnectorBody
  onClose: () => void
}) {
  const [outcome, setOutcome] = useState<Outcome<TestReport> | null>(null)

  const test = useCallback(
    () =>
      attempt(
        createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/connectors/{id}/test', {
          params: { path: { id } },
        }),
      ),
    [id],
  )

  useEffect(() => {
    let closed = false

    async function start() {
      const result = await test()

      if (!closed) {
        setOutcome(result)
      }
    }

    void start()

    return () => {
      closed = true
    }
  }, [test])

  async function again() {
    setOutcome(null)
    setOutcome(await test())
  }

  return (
    <Dialog title={`Test ${name}`} onClose={onClose}>
      <div className="grid gap-4">
        <div aria-live="polite">{outcome ? <Result outcome={outcome} /> : <Waiting />}</div>
        <div className="flex flex-wrap justify-end gap-2">
          <button
            type="button"
            className="lein-button"
            aria-busy={!outcome}
            onClick={() => outcome && void again()}
          >
            Test again
          </button>
          <button type="button" className="lein-button lein-button-primary" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  )
}

function Waiting() {
  return <p className="text-sm text-muted-foreground">Waiting for an answer…</p>
}

function Result({ outcome }: { outcome: Outcome<TestReport> }) {
  if (outcome.ok && outcome.data.ok) {
    const { message, latency_ms } = outcome.data

    return (
      <div className="lein-notice">
        <b>It works</b>
        {message}
        {latency_ms !== undefined && `, answered in ${formatLatency(latency_ms)}`}
      </div>
    )
  }

  return (
    <div className="lein-notice lein-notice-danger">
      <b>It does not work</b>
      {outcome.ok ? outcome.data.error : outcome.message}
    </div>
  )
}
