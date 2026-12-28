import { Download } from 'lucide-react'
import { useId, useState, type ChangeEvent, type FormEvent } from 'react'
import { useRevalidator } from 'react-router'

import { createBrowserClient } from '~/api/client'
import { MessageNotice, SubmitButton, type Message } from '~/components/form'
import { useApi } from '~/lib/use-api'

export function BackupTab() {
  return (
    <div className="grid items-start gap-6 lg:grid-cols-[2fr_3fr]">
      <section className="lein-box grid gap-4 p-5">
        <h2 className="font-medium">Export</h2>
        <p className="text-sm text-muted-foreground">
          The mail server, how you sign in, and your bookmarks, widgets, connectors and embeds, as a
          YAML file. It has no passwords, tokens, keys, sessions or recovery codes in it, so it does
          not replace a backup of the database.
        </p>
        <a className="lein-button justify-self-start" href="/api/v1/settings/export" download>
          <Download size={14} aria-hidden />
          Download YAML
        </a>
      </section>
      <Import />
    </div>
  )
}

function Import() {
  const id = useId()
  const { busy, run } = useApi()
  const { revalidate } = useRevalidator()
  const [yaml, setYaml] = useState('')
  const [message, setMessage] = useState<Message | null>(null)

  async function read(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget
    const file = input.files?.[0]

    if (!file) {
      return
    }

    try {
      setYaml(await file.text())
      setMessage(null)
    } catch {
      setMessage({ kind: 'failed', text: 'The file cannot be read.' })
    }

    // Choosing the same file again reads it again.
    input.value = ''
  }

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().POST('/api/v1/settings/import', { body: { yaml } }),
    )

    if (outcome?.ok) {
      const { applied, mail_password_needed, incomplete_connectors = [] } = outcome.data
      const hints = [
        `Applied: ${applied.join(', ')}.`,
        mail_password_needed && 'Enter the mail password again on the Mail tab.',
        incomplete_connectors.length > 0 &&
          `Enter the credentials again of: ${incomplete_connectors.join(', ')}.`,
      ]

      setYaml('')
      setMessage({ kind: 'done', text: hints.filter(Boolean).join(' ') })
      await revalidate()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <section className="lein-box p-5">
      <h2 className="font-medium">Import</h2>
      <p className="mt-1 mb-4 text-sm text-muted-foreground">
        Applies all of a file or none of it. A section that the file leaves out stays as it is. Its
        bookmarks and widgets replace the ones here; its connectors and embeds are added or updated.
      </p>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <div className="grid gap-1.5">
          <label htmlFor={`${id}-file`} className="text-sm">
            File
          </label>
          <input
            id={`${id}-file`}
            type="file"
            accept=".yaml,.yml,application/yaml,text/yaml"
            className="lein-field"
            onChange={(event) => void read(event)}
          />
        </div>
        <div className="grid gap-1.5">
          <label htmlFor={`${id}-text`} className="text-sm">
            Or its text
          </label>
          <textarea
            id={`${id}-text`}
            className="lein-field lein-code min-h-48"
            spellCheck={false}
            placeholder={'version: 1\nsecurity:\n  trusted_device_days: 30'}
            value={yaml}
            onChange={(event) => setYaml(event.target.value)}
            required
          />
        </div>
        <MessageNotice message={message} />
        <div>
          <SubmitButton busy={busy}>Import</SubmitButton>
        </div>
      </form>
    </section>
  )
}
