import { useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useRevalidator } from 'react-router'

import { createBrowserClient, type DeviceBody, type MeReport, type SessionBody } from '~/api/client'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { RecoveryCodes } from '~/components/recovery-codes'
import { formatDateTime } from '~/lib/health'
import { useApi } from '~/lib/use-api'

interface SecurityTabProps {
  me: MeReport
  mailConfigured: boolean
  sessions: SessionBody[] | null
  devices: DeviceBody[] | null
}

export function SecurityTab({ me, mailConfigured, sessions, devices }: SecurityTabProps) {
  return (
    <div className="grid grid-cols-1 gap-6">
      <Connection client={me.client} />
      <div className="grid items-start gap-6 lg:grid-cols-2">
        <SignIn me={me} mailConfigured={mailConfigured} />
        <div className="grid gap-6">
          <Password />
          <Recovery left={me.recovery_codes_left} />
        </div>
      </div>
      <Sessions sessions={sessions} />
      <Devices devices={devices} />
    </div>
  )
}

function Panel({
  title,
  aside,
  children,
}: {
  title: string
  aside?: ReactNode
  children: ReactNode
}) {
  return (
    <section className="lein-box grid grid-cols-1 gap-4 p-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="font-medium">{title}</h2>
        {aside}
      </div>
      {children}
    </section>
  )
}

function Connection({ client }: { client: MeReport['client'] }) {
  const [label, detail] = client.direct_tailnet
    ? ['Direct Tailnet', 'This device is connected over the tailnet, without the public internet.']
    : client.via_cloudflare
      ? ['Public via Cloudflare', 'This connection comes from the public internet.']
      : ['Direct', 'This connection is not from the tailnet, so it is treated as public.']

  return (
    <Panel
      title="Connection"
      aside={
        <span
          className={`lein-chip ${client.direct_tailnet ? 'lein-chip-strong lein-chip-live' : ''}`}
        >
          {label}
        </span>
      }
    >
      <p className="text-sm text-muted-foreground">
        {detail} Your address is <code className="lein-code">{client.real_ip || 'unknown'}</code>.
      </p>
    </Panel>
  )
}

type SecurityPatch = Partial<MeReport['security']>

function SignIn({ me, mailConfigured }: { me: MeReport; mailConfigured: boolean }) {
  const { security } = me
  const { busy: sending, run } = useApi()
  const { state, revalidate } = useRevalidator()
  // Until the new state is loaded, the switches still show the old one.
  const busy = sending || state === 'loading'
  const [message, setMessage] = useState<Message | null>(null)

  async function change(patch: SecurityPatch, done: string) {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().PATCH('/api/v1/auth/security', { body: patch }),
    )

    if (outcome?.ok) {
      setMessage({ kind: 'done', text: done })
      await revalidate()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  function saveDays(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const days = Number(textOf(new FormData(event.currentTarget), 'days'))
    void change({ trusted_device_days: days }, `New trusted devices last ${days} days.`)
  }

  return (
    <Panel title="Sign-in">
      <Switch
        label="Codes by mail"
        hint="After the password, ask for a code that goes to your address."
        checked={security.email_2fa_enabled}
        disabled={busy}
        onChange={(on) =>
          void change({ email_2fa_enabled: on }, `Codes by mail are ${on ? 'on' : 'off'}.`)
        }
      />
      {security.email_2fa_enabled && !mailConfigured && (
        <output className="lein-notice">
          <b>No mail server is set up</b>
          Until there is one, only a recovery code completes a sign-in.
        </output>
      )}
      <Switch
        label="Tailscale fast path"
        hint="Ask for no code when a device connects directly over the tailnet. Never applies to visitors through Cloudflare or a tunnel."
        checked={security.tailnet_fast_path_enabled}
        disabled={busy}
        onChange={(on) =>
          void change(
            { tailnet_fast_path_enabled: on },
            `The Tailscale fast path is ${on ? 'on' : 'off'}.`,
          )
        }
      />
      <form
        key={security.trusted_device_days}
        method="post"
        className="flex items-end gap-3"
        onSubmit={saveDays}
      >
        <div className="grow">
          <Field
            label="Trust a device for (days)"
            name="days"
            type="number"
            min={1}
            max={90}
            required
            defaultValue={security.trusted_device_days}
          />
        </div>
        <SubmitButton primary={false} busy={busy}>
          Save
        </SubmitButton>
      </form>
      <MessageNotice message={message} />
    </Panel>
  )
}

interface SwitchProps {
  label: string
  hint: string
  checked: boolean
  disabled: boolean
  onChange: (checked: boolean) => void
}

function Switch({ label, hint, checked, disabled, onChange }: SwitchProps) {
  const id = useId()

  return (
    <div className="flex items-start justify-between gap-4">
      <div>
        <label htmlFor={id} className="text-sm">
          {label}
        </label>
        <p id={`${id}-hint`} className="mt-0.5 text-xs text-muted-foreground">
          {hint}
        </p>
      </div>
      <input
        id={id}
        type="checkbox"
        role="switch"
        className="lein-switch"
        aria-checked={checked}
        aria-describedby={`${id}-hint`}
        checked={checked}
        // Not disabled, which would take the keyboard's focus away.
        aria-disabled={disabled}
        onChange={(event) => {
          if (!disabled) {
            onChange(event.target.checked)
          }
        }}
      />
    </div>
  )
}

function Password() {
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [message, setMessage] = useState<Message | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const element = event.currentTarget
    const form = new FormData(element)
    const next = textOf(form, 'new')

    if (next !== textOf(form, 'confirm')) {
      setMessage({ kind: 'failed', text: 'The two new passwords are not the same.' })

      return
    }

    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().POST('/api/v1/auth/password', {
        body: { current_password: textOf(form, 'current'), new_password: next },
      }),
    )

    if (outcome?.ok) {
      element.reset()
      setMessage({ kind: 'done', text: 'Your password is changed. Everywhere else is signed out.' })
      await revalidate()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Panel title="Password">
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <Field
          label="Current password"
          name="current"
          type="password"
          autoComplete="current-password"
          required
        />
        <Field
          label="New password"
          name="new"
          type="password"
          autoComplete="new-password"
          minLength={12}
          maxLength={256}
          hint="At least 12 characters."
          required
        />
        <Field
          label="New password again"
          name="confirm"
          type="password"
          autoComplete="new-password"
          required
        />
        <MessageNotice message={message} />
        <SubmitButton busy={busy}>Change password</SubmitButton>
      </form>
    </Panel>
  )
}

function Recovery({ left }: { left: number }) {
  const dialog = useRef<HTMLDialogElement>(null)
  const form = useRef<HTMLFormElement>(null)
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [codes, setCodes] = useState<string[] | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  const keep = busy || codes !== null

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const password = textOf(new FormData(event.currentTarget), 'password')
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().POST('/api/v1/auth/recovery-codes/regenerate', {
        body: { current_password: password },
      }),
    )

    if (outcome?.ok) {
      setCodes(outcome.data.recovery_codes)
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  function forget() {
    setCodes(null)
    setMessage(null)
    form.current?.reset()

    // Only now: if loading failed, the page and the codes on it would be gone.
    if (codes) {
      void revalidate()
    }
  }

  return (
    <Panel title="Recovery codes" aside={<span className="lein-chip">{left} left</span>}>
      <p className="text-sm text-muted-foreground">
        Each works once in place of a code from the mail. New ones replace all of the old ones.
      </p>
      <button
        type="button"
        className="lein-button justify-self-start"
        onClick={() => dialog.current?.showModal()}
      >
        Make new codes
      </button>
      <dialog
        ref={dialog}
        className="lein-dialog m-auto"
        aria-labelledby="recovery-title"
        // Escape must not lose codes that have replaced the old ones. Some browsers let a second
        // Escape through whatever onCancel says; others do not know closedby.
        closedby={keep ? 'none' : 'closerequest'}
        onCancel={(event) => {
          if (keep) {
            event.preventDefault()
          }
        }}
        onClose={forget}
      >
        <h2 id="recovery-title" className="mb-4 font-medium">
          New recovery codes
        </h2>
        {codes ? (
          <div className="grid gap-5">
            <RecoveryCodes codes={codes} />
            <button
              type="button"
              className="lein-button lein-button-primary justify-self-end"
              onClick={() => dialog.current?.close()}
            >
              I have saved them
            </button>
          </div>
        ) : (
          <form
            ref={form}
            method="post"
            className="grid gap-4"
            onSubmit={(event) => void submit(event)}
          >
            <Field
              label="Current password"
              name="password"
              type="password"
              autoComplete="current-password"
              hint="The codes you have now stop working."
              required
            />
            <MessageNotice message={message} />
            <div className="flex justify-end gap-2">
              <button
                type="button"
                className="lein-button"
                disabled={busy}
                onClick={() => dialog.current?.close()}
              >
                Cancel
              </button>
              <SubmitButton busy={busy}>Make new codes</SubmitButton>
            </div>
          </form>
        )}
      </dialog>
    </Panel>
  )
}

/** Ends a session or the trust in a device, then loads the lists again. */
function useRevoke(path: '/api/v1/auth/sessions/{id}' | '/api/v1/auth/devices/{id}') {
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [message, setMessage] = useState<Message | null>(null)

  async function revoke(id: string) {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().DELETE(path, { params: { path: { id } } }),
    )

    // Gone already is what was wanted.
    if (outcome && !outcome.ok && outcome.status !== 404) {
      setMessage({ kind: 'failed', text: outcome.message })
    } else if (outcome) {
      await revalidate()
    }
  }

  return { busy, message, revoke }
}

function Sessions({ sessions }: { sessions: SessionBody[] | null }) {
  const { busy, message, revoke } = useRevoke('/api/v1/auth/sessions/{id}')

  return (
    <Panel title="Where you are signed in">
      <MessageNotice message={message} />
      <Listed items={sessions} empty="Nowhere.">
        {(items) => (
          <table className="lein-table whitespace-nowrap">
            <thead>
              <tr>
                <th scope="col">Browser</th>
                <th scope="col">Address</th>
                <th scope="col">Last used</th>
                <th scope="col">Signed in</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((session) => (
                <tr key={session.id}>
                  <th scope="row" title={session.user_agent}>
                    {session.label}{' '}
                    {session.current && (
                      <span className="lein-chip lein-chip-strong">This one</span>
                    )}
                  </th>
                  <td>
                    <code className="lein-code">{session.ip_address || '–'}</code>{' '}
                    {session.via_tailnet && <span className="lein-chip">Tailnet</span>}
                  </td>
                  <td>{formatDateTime(session.last_seen_at)}</td>
                  <td>{formatDateTime(session.created_at)}</td>
                  <td className="text-end">
                    {!session.current && (
                      <button
                        type="button"
                        className="lein-button lein-button-danger lein-button-small"
                        disabled={busy}
                        aria-label={`Sign out ${session.label}`}
                        onClick={() => void revoke(session.id)}
                      >
                        Revoke
                      </button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Listed>
    </Panel>
  )
}

function Devices({ devices }: { devices: DeviceBody[] | null }) {
  const { busy, message, revoke } = useRevoke('/api/v1/auth/devices/{id}')

  return (
    <Panel title="Trusted devices">
      <MessageNotice message={message} />
      <Listed items={devices} empty="None. Every sign-in asks for a code.">
        {(items) => (
          <table className="lein-table whitespace-nowrap">
            <thead>
              <tr>
                <th scope="col">Browser</th>
                <th scope="col">Address</th>
                <th scope="col">Last used</th>
                <th scope="col">Trusted until</th>
                <th scope="col">
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((device) => (
                <tr key={device.id}>
                  <th scope="row">{device.label}</th>
                  <td>
                    <code className="lein-code">{device.ip_address || '–'}</code>
                  </td>
                  <td>{formatDateTime(device.last_used_at)}</td>
                  <td>{formatDateTime(device.expires_at)}</td>
                  <td className="text-end">
                    <button
                      type="button"
                      className="lein-button lein-button-danger lein-button-small"
                      disabled={busy}
                      aria-label={`Stop trusting ${device.label}`}
                      onClick={() => void revoke(device.id)}
                    >
                      Revoke
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </Listed>
    </Panel>
  )
}

interface ListedProps<T> {
  items: T[] | null
  empty: string
  children: (items: T[]) => ReactNode
}

function Listed<T>({ items, empty, children }: ListedProps<T>) {
  if (!items || items.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        {items ? empty : 'This could not be loaded. Reload the page.'}
      </p>
    )
  }

  return <div className="relative overflow-x-auto">{children(items)}</div>
}
