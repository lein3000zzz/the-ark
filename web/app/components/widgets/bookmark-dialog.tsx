import { useId, useState, type FormEvent } from 'react'

import { createBrowserClient, type BookmarkBody, type BookmarkRequest } from '~/api/client'
import { DeleteButton, Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { readAssertions, type Problem } from '~/lib/assertions'
import { useApi } from '~/lib/use-api'

import { AssertionFields } from './assertion-fields'

type ProbeType = BookmarkBody['probe']['type']

const PROBE_OPTIONS: { value: ProbeType; label: string }[] = [
  { value: 'none', label: 'Do not check' },
  { value: 'http', label: 'HTTP request' },
  { value: 'tcp', label: 'TCP connection' },
]

const isProbeType = (value: string): value is ProbeType =>
  PROBE_OPTIONS.some((option) => option.value === value)

interface BookmarkDialogProps {
  /** The bookmark to change, or null for a new one. */
  bookmark: BookmarkBody | null
  /** The group a new one goes into, unless another is entered. */
  group?: string
  groups: string[]
  onClose: () => void
  onSaved: () => void
}

export function BookmarkDialog({ bookmark, group, groups, onClose, onSaved }: BookmarkDialogProps) {
  const id = useId()
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const [probe, setProbe] = useState<ProbeType>(bookmark?.probe.type ?? 'http')
  const [problem, setProblem] = useState<Problem | null>(null)
  const [asked, setAsked] = useState(false)

  async function finish(request: ReturnType<typeof run>) {
    const outcome = await request

    if (outcome?.ok) {
      onSaved()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMessage(null)
    setProblem(null)

    const form = new FormData(event.currentTarget)
    const read = probe === 'http' ? readAssertions(form) : null

    if (read && !read.ok) {
      setProblem(read.problem)

      return
    }

    const client = createBrowserClient()
    const body: BookmarkRequest = {
      title: textOf(form, 'title'),
      url: textOf(form, 'url'),
      group_name: textOf(form, 'group'),
      description: textOf(form, 'description'),
      icon: textOf(form, 'icon'),
      probe: {
        type: probe,
        // What the form does not show stays as it was.
        target: probe === 'none' ? (bookmark?.probe.target ?? '') : textOf(form, 'target'),
        interval_sec:
          probe === 'none'
            ? (bookmark?.probe.interval_sec ?? 60)
            : Number(textOf(form, 'interval')),
        tls_skip_verify:
          probe === 'http' ? form.has('skip_verify') : (bookmark?.probe.tls_skip_verify ?? false),
      },
      // Without it, the API keeps what is saved.
      probe_assertions: read?.assertions,
    }

    void finish(
      run(() =>
        bookmark
          ? client.PUT('/api/v1/bookmarks/{id}', { params: { path: { id: bookmark.id } }, body })
          : client.POST('/api/v1/bookmarks', { body }),
      ),
    )
  }

  function remove() {
    if (bookmark) {
      void finish(
        run(() =>
          createBrowserClient().DELETE('/api/v1/bookmarks/{id}', {
            params: { path: { id: bookmark.id } },
          }),
        ),
      )
    }
  }

  return (
    <Dialog title={bookmark ? 'Edit bookmark' : 'Add bookmark'} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={submit}>
        <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
          <Field
            label="Title"
            name="title"
            defaultValue={bookmark?.title}
            maxLength={100}
            autoComplete="off"
            required
          />
          <Field
            label="Icon"
            name="icon"
            defaultValue={bookmark?.icon}
            placeholder="🎬"
            autoComplete="off"
          />
        </div>
        <Field
          label="Address"
          name="url"
          type="url"
          pattern="[hH][tT][tT][pP][sS]?://.+"
          title="Starts with http:// or https://"
          defaultValue={bookmark?.url}
          placeholder="https://nas.example.com"
          maxLength={2048}
          autoComplete="off"
          required
        />
        <div className="grid gap-4 sm:grid-cols-2">
          <Field
            label="Group"
            name="group"
            list={`${id}-groups`}
            defaultValue={bookmark?.group_name ?? group}
            placeholder="Services"
            maxLength={100}
            autoComplete="off"
          />
          <Field
            label="Description"
            name="description"
            defaultValue={bookmark?.description}
            maxLength={500}
            autoComplete="off"
          />
        </div>
        <datalist id={`${id}-groups`}>
          {groups.map((name) => (
            <option key={name} value={name}>
              {name}
            </option>
          ))}
        </datalist>
        <SelectField
          label="Is it up?"
          options={PROBE_OPTIONS}
          value={probe}
          onChange={({ target }) => {
            if (isProbeType(target.value)) {
              setProbe(target.value)
            }
          }}
        />
        {probe !== 'none' && (
          <div className="grid gap-4 sm:grid-cols-[1fr_9rem]">
            <Field
              // Another kind of probe has another kind of target.
              key={probe}
              label={probe === 'http' ? 'Address to request' : 'Host and port'}
              name="target"
              defaultValue={bookmark?.probe.type === probe ? bookmark.probe.target : ''}
              placeholder={probe === 'http' ? 'http://10.0.0.5/health' : 'nas.example.com:22'}
              hint="Empty is the address above."
              autoComplete="off"
            />
            <Field
              label="Every (seconds)"
              name="interval"
              type="number"
              min={10}
              max={86400}
              defaultValue={bookmark?.probe.interval_sec ?? 60}
              required
            />
          </div>
        )}
        {probe === 'http' && (
          <label className="flex items-center gap-2 text-sm">
            <input
              type="checkbox"
              name="skip_verify"
              className="lein-check"
              defaultChecked={bookmark?.probe.tls_skip_verify}
            />
            Accept any certificate
          </label>
        )}
        {probe === 'http' && (
          <AssertionFields saved={bookmark?.probe_assertions} problem={problem} />
        )}
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <SubmitButton busy={busy && !asked}>{bookmark ? 'Save' : 'Add'}</SubmitButton>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
          {bookmark && (
            <span className="ml-auto">
              <DeleteButton
                what="bookmark"
                busy={busy}
                asked={asked}
                onAsk={() => setAsked(true)}
                onDelete={remove}
              />
            </span>
          )}
        </div>
      </form>
    </Dialog>
  )
}
