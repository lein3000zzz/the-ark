import { useState, type FormEvent } from 'react'
import { Link, redirect } from 'react-router'

import { attempt } from '~/api/attempt'
import { createBrowserClient, createServerClient, fetchMeta } from '~/api/client'
import { AuthCard } from '~/components/auth-card'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { RecoveryCodes } from '~/components/recovery-codes'
import { NO_STORE } from '~/lib/cache'

import type { Route } from './+types/setup'

export const meta: Route.MetaFunction = () => [
  { title: 'Setup · The Ark' },
  { name: 'robots', content: 'noindex' },
]

export const headers: Route.HeadersFunction = () => NO_STORE

export async function loader({ request }: Route.LoaderArgs) {
  const installation = await fetchMeta(createServerClient(request))
  if (installation && !installation.setup_required) {
    throw redirect('/', { headers: NO_STORE })
  }

  return { available: installation !== null }
}

const MIN_PASSWORD = 12

export default function Setup({ loaderData }: Route.ComponentProps) {
  const [codes, setCodes] = useState<string[] | null>(null)
  const [message, setMessage] = useState<Message | null>(null)
  const [busy, setBusy] = useState(false)

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()

    const form = new FormData(event.currentTarget)
    const password = textOf(form, 'password')

    if (busy) {
      return
    }

    if (password !== textOf(form, 'confirm')) {
      setMessage({ kind: 'failed', text: 'The two passwords are not the same.' })

      return
    }

    setBusy(true)
    setMessage(null)

    const outcome = await attempt(
      createBrowserClient().POST('/api/v1/auth/setup', {
        body: { email: textOf(form, 'email'), display_name: textOf(form, 'name'), password },
      }),
    )

    setBusy(false)

    if (outcome.ok) {
      setCodes(outcome.data.recovery_codes)
    } else {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  if (codes) {
    return (
      <AuthCard title="Your account is ready">
        <div className="grid gap-6">
          <RecoveryCodes codes={codes} />
          <Link to="/" replace className="lein-button lein-button-primary">
            Continue to The Ark
          </Link>
        </div>
      </AuthCard>
    )
  }

  return (
    <AuthCard title="Set up The Ark">
      {/* post, so that a form sent before the script is there keeps the password out of the address. */}
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <p className="text-sm text-muted-foreground">
          Create the admin account. There is only one chance: once it exists, this page is gone.
        </p>
        {!loaderData.available && (
          <MessageNotice
            message={{ kind: 'failed', text: 'The API does not answer. Reload the page later.' }}
          />
        )}
        <Field
          label="Email"
          name="email"
          type="email"
          autoComplete="username"
          required
          hint="Sign-in codes go here once a mail server is set up."
        />
        <Field label="Display name" name="name" autoComplete="name" maxLength={100} required />
        <Field
          label="Password"
          name="password"
          type="password"
          autoComplete="new-password"
          minLength={MIN_PASSWORD}
          maxLength={256}
          required
          hint={`At least ${MIN_PASSWORD} characters.`}
        />
        <Field
          label="Password again"
          name="confirm"
          type="password"
          autoComplete="new-password"
          required
        />
        <MessageNotice message={message} />
        <SubmitButton busy={busy}>Create account</SubmitButton>
      </form>
    </AuthCard>
  )
}
