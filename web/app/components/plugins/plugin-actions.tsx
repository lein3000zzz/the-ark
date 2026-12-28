import { useState } from 'react'

import type { ActionSpec, ConnectorBody } from '~/api/client'
import { MessageNotice, type Message } from '~/components/form'

import { needsQuestion, PluginActionDialog, usePluginAction, type Wish } from './action-dialog'

interface PluginActionsProps {
  connector: ConnectorBody
  actions: ActionSpec[]
  onDone: () => void
}

/** Everything that a plugin can do with a connector. */
export function PluginActions({ connector, actions, onDone }: PluginActionsProps) {
  const { busy, act } = usePluginAction(connector.id, onDone)
  const [wish, setWish] = useState<Wish | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  if (actions.length === 0) {
    return null
  }

  async function start(spec: ActionSpec) {
    const wanted = { action: spec.name, label: spec.label, spec }

    setMessage(null)

    if (needsQuestion(wanted)) {
      setWish(wanted)
    } else {
      setMessage(await act(wanted, false))
    }
  }

  return (
    <section className="lein-box grid gap-4 p-5" aria-labelledby="plugin-actions">
      <h2 id="plugin-actions" className="font-medium">
        Actions
      </h2>
      <ul className="grid gap-4">
        {actions.map((spec) => {
          const off = isOff(spec, connector)

          return (
            <li key={spec.name} className="flex items-center justify-between gap-4">
              <div className="min-w-0">
                <p className="text-sm">{spec.label}</p>
                <p className="text-xs text-muted-foreground">{off || spec.description}</p>
              </div>
              <button
                type="button"
                className="lein-button lein-button-small"
                aria-label={spec.label}
                aria-busy={busy}
                disabled={off !== ''}
                onClick={() => void start(spec)}
              >
                Run
              </button>
            </li>
          )
        })}
      </ul>
      <MessageNotice message={message} />
      {wish && (
        <PluginActionDialog
          wish={wish}
          busy={busy}
          onConfirm={() => act(wish, true)}
          onClose={() => setWish(null)}
        />
      )}
    </section>
  )
}

/** Why an action cannot be done, or nothing if it can. The API looks at it once more. */
export function isOff({ config_gate }: ActionSpec, { enabled, config }: ConnectorBody): string {
  if (!enabled) {
    return 'The connector is paused.'
  }

  return config_gate && config[config_gate] !== true
    ? 'This is turned off in the settings of the connector.'
    : ''
}
