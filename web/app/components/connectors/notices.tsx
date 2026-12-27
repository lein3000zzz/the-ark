import type { ConnectorBody } from '~/api/client'

/** For a snapshot whose fields are not the ones this version knows. */
export function NothingYet() {
  return (
    <div className="lein-notice">
      <b>There is nothing to show yet</b>
      What was read last is from another version of The Ark. The next poll replaces it.
    </div>
  )
}

/** What is wrong with a system that does answer. */
export function Trouble({ connector, title }: { connector: ConnectorBody; title: string }) {
  if (connector.last_status !== 'degraded' || !connector.last_error) {
    return null
  }

  return (
    <div className="lein-notice lein-notice-danger" role="alert">
      <b>{title}</b>
      <span className="break-words">{connector.last_error}</span>
    </div>
  )
}

export interface Note {
  part: string
  message: string
}

/** What could not be read, while the rest could. */
export function Notes({ notes, labels }: { notes: Note[]; labels: Record<string, string> }) {
  if (notes.length === 0) {
    return null
  }

  return (
    <div className="lein-notice">
      <b>Not everything could be read</b>
      <ul className="grid gap-0.5">
        {notes.map(({ part, message }) => (
          <li key={part} className="break-words">
            {labels[part] ?? part}: {message}
          </li>
        ))}
      </ul>
    </div>
  )
}
