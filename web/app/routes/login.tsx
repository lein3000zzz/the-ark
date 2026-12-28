import { useEffect, useRef, useState, type FormEvent } from 'react'
import { redirect, useNavigate } from 'react-router'

import { attempt } from '~/api/attempt'
import {
  createBrowserClient,
  createServerClient,
  fetchMeta,
  fetchSession,
  MAIL_TIMEOUT_MS,
  type LoginReport,
} from '~/api/client'
import { AuthCard } from '~/components/auth-card'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { NO_STORE } from '~/lib/cache'
import { safeNext } from '~/lib/next'

import type { Route } from './+types/login'

export const meta: Route.MetaFunction = () => [
  { title: 'Sign in · The Ark' },
  { name: 'robots', content: 'noindex' },
]

export const headers: Route.HeadersFunction = () => NO_STORE

export async function loader({ request, url }: Route.LoaderArgs) {
  const client = createServerClient(request)
  const [installation, session] = await Promise.all([fetchMeta(client), fetchSession(client)])

  if (installation?.setup_required) {
    throw redirect('/setup', { headers: NO_STORE })
  }

  const next = safeNext(url.searchParams.get('next'))

  // Only when the dashboard would let them in too, or the two would send them back and forth.
  if (installation && session.state === 'signed-in') {
    throw redirect(next, { headers: NO_STORE })
  }

  return { next, available: installation !== null }
}

export default function Login({ loaderData }: Route.ComponentProps) {
  const { next, available } = loaderData
  const navigate = useNavigate()
  const [challenge, setChallenge] = useState<LoginReport | null>(null)
  const [message, setMessage] = useState<Message | null>(
    available ? null : { kind: 'failed', text: 'The API does not answer. Try again later.' },
  )

  const enter = () => void navigate(next, { replace: true })

  return challenge ? (
    <CodeStep
      challenge={challenge}
      onDone={enter}
      onOver={(text) => {
        setChallenge(null)
        setMessage(text ? { kind: 'failed', text } : null)
      }}
    />
  ) : (
    <PasswordStep
      message={message}
      onMessage={setMessage}
      onReport={(report) => (report.status === 'signed_in' ? enter() : setChallenge(report))}
    />
  )
}

interface PasswordStepProps {
  message: Message | null
  onMessage: (message: Message | null) => void
  onReport: (report: LoginReport) => void
}

function PasswordStep({ message, onMessage, onReport }: PasswordStepProps) {
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    if (busy) {
      return
    }

    const form = new FormData(event.currentTarget)

    setBusy(true)
    onMessage(null)

    const outcome = await attempt(
      createBrowserClient(MAIL_TIMEOUT_MS).POST('/api/v1/auth/login', {
        body: { email: textOf(form, 'email'), password: textOf(form, 'password') },
      }),
    )

    setBusy(false)

    if (outcome.ok) {
      onReport(outcome.data)
    } else {
      onMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <AuthCard title="Sign in to The Ark">
      {/* post, so that a form sent before the script is there keeps the password out of the address. */}
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <Field label="Email" name="email" type="email" autoComplete="username" required />
        <Field
          label="Password"
          name="password"
          type="password"
          autoComplete="current-password"
          required
        />
        <MessageNotice message={message} />
        <SubmitButton busy={busy}>Sign in</SubmitButton>
      </form>
    </AuthCard>
  )
}

const MAIL_PROBLEMS = {
  not_configured: 'No mail server is set up, so there is no code to send.',
  send_failed: 'The mail server did not take the message.',
}

function describeMail(report: LoginReport): Message {
  if (report.mail_sent) {
    return { kind: 'done', text: `A code is on its way to ${report.email_hint}.` }
  }

  const problem = MAIL_PROBLEMS[report.mail_error ?? 'send_failed']

  return { kind: 'failed', text: `${problem} Use one of your recovery codes instead.` }
}

interface CodeStepProps {
  challenge: LoginReport
  onDone: () => void
  /** The sign-in starts again, because it has to or because the visitor wants to. */
  onOver: (reason?: string) => void
}

function CodeStep({ challenge, onDone, onOver }: CodeStepProps) {
  const [recovery, setRecovery] = useState(!challenge.mail_sent)
  const [message, setMessage] = useState<Message | null>(() => describeMail(challenge))
  const [busy, setBusy] = useState<'verify' | 'resend' | null>(null)
  const form = useRef<HTMLFormElement>(null)

  const focusCode = () => form.current?.querySelector<HTMLInputElement>('[name=code]')?.focus()

  useEffect(focusCode, [recovery])

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    if (busy) {
      return
    }

    const fields = new FormData(event.currentTarget)

    setBusy('verify')
    setMessage(null)

    const outcome = await attempt(
      createBrowserClient().POST('/api/v1/auth/verify-2fa', {
        body: { code: textOf(fields, 'code'), remember_device: fields.has('remember') },
      }),
    )

    setBusy(null)

    if (outcome.ok) {
      onDone()
    } else if (outcome.status === 410) {
      onOver(outcome.message)
    } else {
      setMessage({ kind: 'failed', text: outcome.message })
      focusCode()
    }
  }

  async function resend() {
    if (busy) {
      return
    }

    setBusy('resend')
    setMessage(null)

    const outcome = await attempt(
      createBrowserClient(MAIL_TIMEOUT_MS).POST('/api/v1/auth/resend-2fa'),
    )

    setBusy(null)

    if (outcome.ok) {
      setMessage(describeMail(outcome.data))
    } else if (outcome.status === 410) {
      onOver(outcome.message)
    } else {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <AuthCard title={recovery ? 'Enter a recovery code' : 'Enter the code'}>
      <form
        ref={form}
        method="post"
        className="grid gap-4"
        onSubmit={(event) => void submit(event)}
      >
        <MessageNotice message={message} />
        {recovery ? (
          <Field
            key="recovery"
            label="Recovery code"
            name="code"
            autoComplete="off"
            autoCapitalize="characters"
            spellCheck={false}
            placeholder="XXXX-XXXX"
            maxLength={20}
            required
          />
        ) : (
          <Field
            key="otp"
            label="Six-digit code"
            name="code"
            inputMode="numeric"
            autoComplete="one-time-code"
            pattern="[0-9 ]{6,7}"
            title="Six digits"
            maxLength={7}
            required
          />
        )}
        <label className="flex items-center gap-3 text-sm">
          <input type="checkbox" name="remember" className="lein-check" />
          Trust this device
        </label>
        <SubmitButton busy={busy === 'verify'}>Continue</SubmitButton>
        <div className="flex flex-wrap justify-between gap-2">
          <button
            type="button"
            className="lein-button lein-button-quiet lein-button-small"
            onClick={() => {
              setMessage(null)
              setRecovery(!recovery)
            }}
          >
            {recovery ? 'Enter the code from the mail' : 'Use a recovery code'}
          </button>
          {!recovery && (
            <button
              type="button"
              className="lein-button lein-button-quiet lein-button-small"
              aria-busy={busy === 'resend'}
              onClick={() => void resend()}
            >
              Send another code
            </button>
          )}
          <button
            type="button"
            className="lein-button lein-button-quiet lein-button-small"
            onClick={() => onOver()}
          >
            Start again
          </button>
        </div>
      </form>
    </AuthCard>
  )
}
