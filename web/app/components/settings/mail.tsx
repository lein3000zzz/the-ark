import { useId, useState, type FormEvent } from 'react'
import { useRevalidator } from 'react-router'

import { createBrowserClient, MAIL_TIMEOUT_MS, type MailBody } from '~/api/client'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { useApi } from '~/lib/use-api'

const SECURITY_LABELS: Record<MailBody['security'], string> = {
  starttls: 'STARTTLS (port 587)',
  tls: 'TLS (port 465)',
  none: 'Plain, without encryption',
}

const isSecurity = (value: string): value is MailBody['security'] =>
  Object.hasOwn(SECURITY_LABELS, value)

export function MailTab({ mail, email }: { mail: MailBody | null; email: string }) {
  if (!mail) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        The mail settings could not be loaded. Reload the page.
      </div>
    )
  }

  return (
    <div className="grid items-start gap-6 lg:grid-cols-[3fr_2fr]">
      <Server mail={mail} />
      <Test configured={mail.configured} email={email} />
    </div>
  )
}

function Server({ mail }: { mail: MailBody }) {
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [message, setMessage] = useState<Message | null>(null)
  const securityId = useId()

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const element = event.currentTarget
    const form = new FormData(element)
    const security = textOf(form, 'security')

    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().PUT('/api/v1/settings/mail', {
        body: {
          host: textOf(form, 'host'),
          port: Number(textOf(form, 'port')),
          security: isSecurity(security) ? security : 'starttls',
          username: textOf(form, 'username'),
          password: textOf(form, 'password'),
          from_address: textOf(form, 'from_address'),
          from_name: textOf(form, 'from_name'),
        },
      }),
    )

    if (outcome?.ok) {
      const password = element.elements.namedItem('password')
      if (password instanceof HTMLInputElement) {
        password.value = ''
      }

      setMessage({ kind: 'done', text: 'Saved. Send a test message to see that it works.' })
      await revalidate()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <section className="lein-box p-5">
      <h2 className="font-medium">Mail server (Stalwart SMTP)</h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        Sends the codes for signing in. Its certificate has to be valid.
      </p>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
          <Field
            label="Host"
            name="host"
            defaultValue={mail.host}
            placeholder="mail.example.com"
            autoComplete="off"
            required
          />
          <Field
            label="Port"
            name="port"
            type="number"
            min={1}
            max={65535}
            defaultValue={mail.port}
            required
          />
        </div>
        <div className="grid gap-1.5">
          <label htmlFor={securityId} className="text-sm">
            Security
          </label>
          <select
            id={securityId}
            name="security"
            className="lein-field"
            defaultValue={mail.security}
          >
            {Object.entries(SECURITY_LABELS).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </select>
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label="Username" name="username" defaultValue={mail.username} autoComplete="off" />
          <Field
            label="Password"
            name="password"
            type="password"
            autoComplete="new-password"
            placeholder={mail.has_password ? 'Saved — leave blank to keep' : ''}
          />
          <Field
            label="From address"
            name="from_address"
            type="email"
            defaultValue={mail.from_address}
            placeholder="ark@example.com"
            required
          />
          <Field
            label="From name"
            name="from_name"
            defaultValue={mail.from_name}
            placeholder="The Ark"
            maxLength={100}
          />
        </div>
        <MessageNotice message={message} />
        <div>
          <SubmitButton busy={busy}>Save</SubmitButton>
        </div>
      </form>
    </section>
  )
}

function Test({ configured, email }: { configured: boolean; email: string }) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const to = textOf(new FormData(event.currentTarget), 'to')

    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(MAIL_TIMEOUT_MS).POST('/api/v1/settings/mail/test', { body: { to } }),
    )

    if (!outcome) {
      return
    }

    if (outcome.ok && outcome.data.sent) {
      setMessage({ kind: 'done', text: `Sent to ${outcome.data.to}.` })
    } else {
      setMessage({
        kind: 'failed',
        text: outcome.ok ? (outcome.data.error ?? 'The message was not sent.') : outcome.message,
      })
    }
  }

  return (
    <section className="lein-box p-5">
      <h2 className="font-medium">Send a test message</h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        {configured ? 'Uses the saved settings.' : 'Save the mail server first.'}
      </p>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <Field
          label="To"
          name="to"
          type="email"
          placeholder={email}
          hint="Empty is your address."
        />
        <MessageNotice message={message} />
        <div>
          <SubmitButton primary={false} busy={busy} disabled={!configured}>
            Send test message
          </SubmitButton>
        </div>
      </form>
    </section>
  )
}
