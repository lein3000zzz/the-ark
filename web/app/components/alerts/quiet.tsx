import { useState, useSyncExternalStore, type FormEvent } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type AlertSettingsBody,
  type AlertSettingsRequest,
} from '~/api/client'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { SwitchField } from '~/components/form-switch'
import { withSaved } from '~/lib/alert-form'
import { settingsRequest, zoneChoices, zoneFor } from '~/lib/alert-settings'
import { formatHold } from '~/lib/alert-words'
import { formatDateTime } from '~/lib/health'
import { useApi } from '~/lib/use-api'

import { LoadFailure } from './parts'

interface QuietTabProps {
  settings: AlertSettingsBody | null
  onReload: () => void
}

/** When it is quiet, and who notices when The Ark itself is. */
export function QuietTab({ settings, onReload }: QuietTabProps) {
  if (!settings) {
    return <LoadFailure what="The settings" onRetry={onReload} />
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] items-start gap-6 xl:grid-cols-2">
      <QuietHours settings={settings} onSaved={onReload} />
      <Heartbeat settings={settings} onSaved={onReload} />
    </div>
  )
}

interface SettingsProps {
  settings: AlertSettingsBody
  onSaved: () => void
}

function useSave({ settings, onSaved }: SettingsProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function save(changes: Partial<AlertSettingsRequest>): Promise<boolean> {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().PUT('/api/v1/alerts/settings', {
        body: settingsRequest(settings, changes),
      }),
    )

    if (outcome) {
      setMessage(
        outcome.ok ? { kind: 'done', text: 'Saved.' } : { kind: 'failed', text: outcome.message },
      )
    }

    if (outcome?.ok) {
      onSaved()
    }

    return outcome?.ok ?? false
  }

  return { busy, message, save }
}

const never = () => () => {}

interface Zones {
  /** That of the browser. */
  own: string
  known: string[]
}

// The server has other names than the browser may have, and cannot know where someone is.
const NO_ZONES: Zones = { own: '', known: [] }
let zones: Zones | undefined

const readZones = (): Zones =>
  (zones ??= {
    own: Intl.DateTimeFormat().resolvedOptions().timeZone ?? '',
    known: Intl.supportedValuesOf('timeZone'),
  })

function QuietHours(props: SettingsProps) {
  const { quiet_hours, quiet_now } = props.settings
  const { busy, message, save } = useSave(props)
  const { own, known } = useSyncExternalStore(never, readZones, () => NO_ZONES)
  const [chosen, setChosen] = useState<string | null>(null)
  const zone = chosen ?? zoneFor(quiet_hours, own)

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const form = new FormData(event.currentTarget)

    void save({
      quiet_hours: {
        enabled: form.has('enabled'),
        start: textOf(form, 'start'),
        end: textOf(form, 'end'),
        timezone: zone,
      },
    })
  }

  return (
    <section className="lein-box p-5" aria-labelledby="quiet-title">
      <h2 id="quiet-title" className="flex flex-wrap items-center gap-2 font-medium">
        Quiet hours
        {quiet_now && <span className="lein-chip lein-chip-strong">Now</span>}
      </h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        Warnings wait for one summary in the morning. What is critical is sent at once all the same.
      </p>
      <form method="post" className="grid gap-4" onSubmit={submit}>
        <SwitchField label="Turned on" name="enabled" defaultChecked={quiet_hours.enabled} />
        <div className="grid grid-cols-2 gap-4">
          <Field label="From" name="start" type="time" defaultValue={quiet_hours.start} required />
          <Field label="Until" name="end" type="time" defaultValue={quiet_hours.end} required />
        </div>
        <SelectField
          label="Time zone"
          value={zone}
          onChange={({ currentTarget }) => setChosen(currentTarget.value)}
          options={zoneChoices(known, zone).map((name) => ({
            value: name,
            label: name.replaceAll('_', ' '),
          }))}
        />
        <MessageNotice message={message} />
        <div>
          <SubmitButton busy={busy}>Save</SubmitButton>
        </div>
      </form>
    </section>
  )
}

const INTERVALS = [60, 300, 600, 900, 1800, 3600]

function Heartbeat(props: SettingsProps) {
  const { heartbeat_enabled, heartbeat_interval_sec, has_heartbeat_url, last_ping_at, last_error } =
    props.settings
  const { busy, message, save } = useSave(props)
  const [forgetting, setForgetting] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const element = event.currentTarget
    const form = new FormData(element)
    const url = textOf(form, 'url').trim()
    const saved = await save({
      heartbeat_enabled: form.has('enabled'),
      heartbeat_interval_sec: Number(textOf(form, 'interval')),
      ...(url && { heartbeat_url: url }),
      ...(form.has('forget') && { forget_heartbeat_url: true }),
    })
    const field = element.elements.namedItem('url')

    // It is never shown again, as whoever has it can say that all is well.
    if (saved && field instanceof HTMLInputElement) {
      field.value = ''
      setForgetting(false)
    }
  }

  return (
    <section className="lein-box p-5" aria-labelledby="heartbeat-title">
      <h2 id="heartbeat-title" className="font-medium">
        Heartbeat
      </h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        The Ark calls an address of another service again and again. When the calls stop, that
        service raises the alarm, which The Ark could not do itself.
      </p>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <SwitchField label="Turned on" name="enabled" defaultChecked={heartbeat_enabled} />
        <div className="grid gap-2">
          <Field
            label="Address to call"
            name="url"
            // Like a password, but one that has to look like an address.
            type="url"
            pattern="[hH][tT][tT][pP][sS]?://.+"
            title="Starts with http:// or https://"
            placeholder={
              has_heartbeat_url ? 'Saved. Leave blank to keep it' : 'https://hc.example.com/ping/…'
            }
            hint="Such as a check of Healthchecks or a push monitor of Uptime Kuma. It is never shown again."
            maxLength={2048}
            autoComplete="off"
            disabled={forgetting}
          />
          {has_heartbeat_url && (
            <label className="flex items-center gap-2 text-xs text-muted-foreground">
              <input
                type="checkbox"
                name="forget"
                className="lein-check"
                checked={forgetting}
                onChange={({ currentTarget }) => setForgetting(currentTarget.checked)}
              />
              Remove the saved address
            </label>
          )}
        </div>
        <SelectField
          label="Every"
          name="interval"
          defaultValue={heartbeat_interval_sec}
          options={withSaved(INTERVALS, heartbeat_interval_sec).map((seconds) => ({
            value: String(seconds),
            label: formatHold(seconds),
          }))}
        />
        <MessageNotice message={message} />
        <div>
          <SubmitButton busy={busy}>Save</SubmitButton>
        </div>
      </form>
      <div className="mt-5 grid justify-items-start gap-3 border-t border-border pt-4 text-sm">
        <p className="text-muted-foreground">
          {last_ping_at ? `Last arrived ${formatDateTime(last_ping_at)}.` : 'None has arrived yet.'}
        </p>
        {last_error && (
          <p className="text-xs break-words text-destructive">The last one failed: {last_error}</p>
        )}
        <Ping ready={has_heartbeat_url} onDone={props.onSaved} />
      </div>
    </section>
  )
}

function Ping({ ready, onDone }: { ready: boolean; onDone: () => void }) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function ping() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/alerts/heartbeat/test'),
    )

    if (!outcome) {
      return
    }

    setMessage(
      outcome.ok && outcome.data.ok
        ? { kind: 'done', text: outcome.data.message || 'It arrived.' }
        : {
            kind: 'failed',
            text: outcome.ok ? (outcome.data.error ?? 'It did not arrive.') : outcome.message,
          },
    )
    onDone()
  }

  return (
    <>
      <button
        type="button"
        className="lein-button lein-button-small"
        aria-busy={busy}
        disabled={!ready}
        onClick={() => void ping()}
      >
        Test ping
      </button>
      {!ready && <p className="text-xs text-muted-foreground">Save an address first.</p>}
      <MessageNotice message={message} />
    </>
  )
}
