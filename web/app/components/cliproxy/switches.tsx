import { useState } from 'react'

import { SwitchField } from '~/components/form-switch'
import type { CLIProxyPayload, CLIProxySwitch } from '~/lib/cliproxy'
import { setSwitch, type ProxyActions } from '~/lib/cliproxy-actions'

import { ReadOnlyChip } from './action-button'

const SWITCHES: { key: CLIProxySwitch; title: string; hint: string }[] = [
  {
    key: 'switch_project',
    title: 'Switch project',
    hint: 'When the quota of a project is used up, the proxy goes on with another one.',
  },
  {
    key: 'switch_preview_model',
    title: 'Switch to preview models',
    hint: 'When the quota of a model is used up, the proxy goes on with its preview version.',
  },
  {
    key: 'logging_to_file',
    title: 'Log to files',
    hint: 'The log below is read from these files.',
  },
  { key: 'debug', title: 'Debug log', hint: 'Writes more details into the log.' },
  {
    key: 'request_log',
    title: 'Request log',
    hint: 'Writes down every request and its answer in full, private texts included.',
  },
  {
    key: 'usage_statistics_enabled',
    title: 'Usage statistics',
    hint: 'Keeps a record of each request for whoever collects them.',
  },
]

/** For how long a change is taken for what is so, while what was read says something else. */
const TRUSTED_MS = 20_000

type Changes = Partial<Record<CLIProxySwitch, { value: boolean }>>

/** What it was before a change, unless something else has been changed about it since. */
const without = (changes: Changes, key: CLIProxySwitch, change: { value: boolean }): Changes =>
  changes[key] === change ? { ...changes, [key]: undefined } : changes

interface SwitchesProps {
  switches: CLIProxyPayload['switches']
  actions: ProxyActions
}

/** The settings of the proxy that are on or off. */
export function Switches({ switches, actions }: SwitchesProps) {
  // What was changed lately. What is read next may still be from before that.
  const [changes, setChanges] = useState<Changes>({})

  async function change(key: CLIProxySwitch, title: string, value: boolean) {
    if (actions.running) {
      return
    }

    const made = { value }
    const forget = () => setChanges((current) => without(current, key, made))

    setChanges((current) => ({ ...current, [key]: made }))

    if (await actions.act(setSwitch(key, title, value))) {
      setTimeout(forget, TRUSTED_MS)
    } else {
      forget()
    }
  }

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="switches-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="switches-title" className="font-medium">
          Settings of the proxy
        </h2>
        <ReadOnlyChip reason={actions.readOnly} />
      </header>
      <ul className="grid gap-x-8 gap-y-5 md:grid-cols-2">
        {SWITCHES.map(({ key, title, hint }) => {
          const known = switches[key] ?? null
          const value = changes[key]?.value ?? known

          return (
            <li key={key}>
              {actions.readOnly || value === null ? (
                <div className="grid gap-1">
                  <p className="flex items-center gap-2 text-sm">
                    <span className={`lein-chip ${value ? 'lein-chip-strong lein-chip-live' : ''}`}>
                      {value === null ? 'Not known' : value ? 'On' : 'Off'}
                    </span>
                    {title}
                  </p>
                  <p className="text-xs text-muted-foreground">{hint}</p>
                </div>
              ) : (
                <SwitchField
                  label={title}
                  hint={hint}
                  checked={value}
                  aria-busy={actions.running?.key === key}
                  onChange={({ target }) => void change(key, title, target.checked)}
                />
              )}
            </li>
          )
        })}
      </ul>
    </section>
  )
}
