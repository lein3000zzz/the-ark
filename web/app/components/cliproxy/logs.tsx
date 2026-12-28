import { ArrowDownToLine, RefreshCw } from 'lucide-react'
import { useCallback, useEffect, useRef, useState } from 'react'

import { attempt, type Outcome } from '~/api/attempt'
import { CONNECTOR_TIMEOUT_MS, createBrowserClient, type CLIProxyLogs } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { appendLogs } from '~/lib/cliproxy'
import { formatDateTime } from '~/lib/health'
import { formatBytes } from '~/lib/units'
import { useLoaded } from '~/lib/use-loaded'

const Failure = ({ text }: { text: string }) => (
  <div className="lein-notice lein-notice-danger" role="alert">
    <b>It could not be read</b>
    <span className="break-words">{text}</span>
  </div>
)

const Waiting = ({ label }: { label: string }) => (
  <div className="lein-placeholder h-40" aria-busy aria-label={label} />
)

interface ReadLogs {
  logs: CLIProxyLogs
  /** Whether nothing came after what was there. */
  quiet: boolean
}

/** The log of the proxy. It is read when this is opened, and is stored nowhere here. */
export function Logs({ connector }: { connector: string }) {
  const load = useCallback(
    /** Reads the end of the log, or what came after what is there. */
    async (before: CLIProxyLogs | null): Promise<Outcome<ReadLogs>> => {
      const cursor = before?.next_cursor
      const outcome = await attempt(
        createBrowserClient(CONNECTOR_TIMEOUT_MS).GET('/api/v1/connectors/{id}/cliproxy/logs', {
          params: {
            path: { id: connector },
            query: cursor ? { cursor, limit: 500 } : { limit: 200 },
          },
        }),
      )

      return outcome.ok
        ? {
            ok: true,
            data: {
              logs: appendLogs(before, outcome.data),
              quiet: before !== null && outcome.data.lines.length === 0,
            },
          }
        : outcome
    },
    [connector],
  )
  const { data, failure, busy, again } = useLoaded<ReadLogs, CLIProxyLogs | null>(load, null)
  const box = useRef<HTMLPreElement>(null)
  const logs = data?.logs

  // The newest lines are at the end.
  useEffect(() => {
    if (logs) {
      box.current?.scrollTo({ top: box.current.scrollHeight })
    }
  }, [logs])

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="logs-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="logs-title" className="font-medium">
          Log
        </h2>
        <span className="flex flex-wrap items-center gap-2">
          <output className="text-xs text-muted-foreground">
            {data?.quiet && !busy && !failure && 'Nothing new'}
          </output>
          {logs?.next_cursor && (
            <button
              type="button"
              className="lein-button lein-button-small"
              aria-busy={busy}
              onClick={() => again(logs)}
            >
              <ArrowDownToLine size={13} aria-hidden />
              Load newer
            </button>
          )}
          <button
            type="button"
            className="lein-button lein-button-small"
            aria-busy={busy}
            onClick={() => again(null)}
          >
            <RefreshCw size={13} aria-hidden />
            Refresh
          </button>
        </span>
      </header>
      {failure && <Failure text={failure} />}
      {!logs ? (
        !failure && <Waiting label="Reading the log" />
      ) : !logs.logging_to_file ? (
        <div className="lein-notice">
          <b>The proxy does not log to files</b>
          There is nothing to read until “Log to files” is turned on, above or as{' '}
          <code className="lein-code">logging-to-file</code> in the config of the proxy.
        </div>
      ) : logs.lines.length === 0 ? (
        <p className="text-sm text-muted-foreground">The log is empty.</p>
      ) : (
        <pre
          ref={box}
          className="lein-code max-h-[32rem] overflow-auto"
          // Without this the keyboard could not scroll it.
          // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
          tabIndex={0}
          aria-label="Lines of the log"
        >
          {logs.lines.join('\n')}
        </pre>
      )}
      <p className="text-xs text-muted-foreground">
        What looks like a credential is taken out before it gets here.
      </p>
    </section>
  )
}

interface ErrorLogsProps {
  connector: string
  /** Whether the proxy writes down all requests, and then none of these. */
  all: boolean
}

/** The files that the proxy has written about requests that failed. */
export function ErrorLogs({ connector, all }: ErrorLogsProps) {
  const load = useCallback(
    () =>
      attempt(
        createBrowserClient(CONNECTOR_TIMEOUT_MS).GET(
          '/api/v1/connectors/{id}/cliproxy/error-logs',
          { params: { path: { id: connector } } },
        ),
      ),
    [connector],
  )
  const { data, failure, busy, again } = useLoaded(load, null)
  const [open, setOpen] = useState<string | null>(null)
  const files = data?.files

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="error-logs-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="error-logs-title" className="font-medium">
          Failed requests
        </h2>
        <button
          type="button"
          className="lein-button lein-button-small"
          aria-busy={busy}
          onClick={() => again(null)}
        >
          <RefreshCw size={13} aria-hidden />
          Refresh
        </button>
      </header>
      {failure && <Failure text={failure} />}
      {!files ? (
        !failure && <Waiting label="Reading the list" />
      ) : files.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {all
            ? 'While “Request log” is on, the proxy keeps no files about failed requests alone.'
            : 'The proxy has no files about failed requests.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">File</th>
                <th scope="col">Written</th>
                <th scope="col" className="lein-table-number">
                  Size
                </th>
                <th scope="col">Text</th>
              </tr>
            </thead>
            <tbody>
              {files.map(({ name, size, modified_at }) => (
                <tr key={name}>
                  <th scope="row" className="min-w-48 break-all">
                    <code className="lein-code">{name}</code>
                  </th>
                  <td className="whitespace-nowrap text-muted-foreground">
                    {formatDateTime(modified_at)}
                  </td>
                  <td className="lein-table-number whitespace-nowrap">{formatBytes(size)}</td>
                  <td>
                    <button
                      type="button"
                      className="lein-button lein-button-small"
                      aria-label={`View ${name}`}
                      onClick={() => setOpen(name)}
                    >
                      View
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {open && (
        <ErrorLogDialog
          key={open}
          connector={connector}
          name={open}
          onClose={() => setOpen(null)}
        />
      )}
    </section>
  )
}

function ErrorLogDialog({
  connector,
  name,
  onClose,
}: {
  connector: string
  name: string
  onClose: () => void
}) {
  const load = useCallback(
    () =>
      attempt(
        createBrowserClient(CONNECTOR_TIMEOUT_MS).GET(
          '/api/v1/connectors/{id}/cliproxy/error-logs/{name}',
          { params: { path: { id: connector, name } } },
        ),
      ),
    [connector, name],
  )
  const { data: file, failure } = useLoaded(load, null)

  return (
    <Dialog title={name} wide onClose={onClose}>
      <div className="grid grid-cols-[minmax(0,1fr)] gap-4">
        {failure && <Failure text={failure} />}
        {!file && !failure && <Waiting label="Reading the file" />}
        {file?.truncated && (
          <p className="text-xs text-muted-foreground">
            The file is too long to show all of it, so the middle is left out.
          </p>
        )}
        {file && (
          <pre
            className="lein-code max-h-[60dvh] overflow-auto break-all whitespace-pre-wrap!"
            // oxlint-disable-next-line jsx-a11y/no-noninteractive-tabindex
            tabIndex={0}
            aria-label="Text of the file"
          >
            {file.text || 'The file is empty.'}
          </pre>
        )}
        <div>
          <button type="button" className="lein-button" onClick={onClose}>
            Close
          </button>
        </div>
      </div>
    </Dialog>
  )
}
