import { useState, type FormEvent } from 'react'

import { createBrowserClient, type ConnectorBody, type WidgetBody } from '~/api/client'
import { DeleteButton, Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { ownerOfWidget } from '~/lib/plugins'
import { usePluginList, usePlugins } from '~/lib/plugins-context'
import { useApi } from '~/lib/use-api'
import { configOf, displayOf, pinOf, withPin, type Display } from '~/lib/widget-config'
import { groupOf, isWidgetKind, widgetChoices, type WidgetChoice } from '~/lib/widgets'

import { DisplaySettings, PinnedConnector } from './display-settings'

const ALL_GROUPS = ''

interface AddWidgetProps {
  onClose: () => void
  onSaved: () => void
}

export function AddWidgetDialog({ onClose, onSaved }: AddWidgetProps) {
  const { busy, run } = useApi()
  const [adding, setAdding] = useState<string | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  const choices = widgetChoices(usePluginList())

  async function add({ kind, title }: WidgetChoice) {
    setAdding(kind)
    setMessage(null)

    // How large it is, and where there is room for it, is up to the API.
    const outcome = await run(() =>
      createBrowserClient().POST('/api/v1/widgets', { body: { kind, title } }),
    )

    if (outcome?.ok) {
      onSaved()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title="Add widget" onClose={onClose}>
      <ul className="grid gap-4">
        {choices.map((choice) => {
          const { kind, title, summary } = choice

          return (
            <li key={kind} className="flex items-center justify-between gap-4">
              <div className="min-w-0">
                <p className="text-sm">{title}</p>
                <p className="text-xs text-muted-foreground">{summary}</p>
              </div>
              <button
                type="button"
                className="lein-button lein-button-small"
                aria-label={`Add ${title}`}
                aria-busy={busy && adding === kind}
                onClick={() => void add(choice)}
              >
                Add
              </button>
            </li>
          )
        })}
      </ul>
      <div className="mt-5 grid gap-4">
        <MessageNotice message={message} />
        <button type="button" className="lein-button justify-self-end" onClick={onClose}>
          Close
        </button>
      </div>
    </Dialog>
  )
}

interface EditWidgetProps extends AddWidgetProps {
  widget: WidgetBody
  /** The groups of bookmarks there are. */
  groups: string[]
  /** The connectors there are, of every kind, or null if they were not loaded. */
  connectors: ConnectorBody[] | null
}

export function EditWidgetDialog({
  widget,
  groups,
  connectors,
  onClose,
  onSaved,
}: EditWidgetProps) {
  const { busy, run } = useApi()
  const [asked, setAsked] = useState(false)
  const [message, setMessage] = useState<Message | null>(null)
  // What can be chosen for the widget of a plugin that this app does not know is not known either.
  const known = isWidgetKind(widget.kind) ? widget.kind : null
  const [display, setDisplay] = useState<Display>(() =>
    displayOf(known ?? 'connector_summary', widget.config),
  )
  const owner = ownerOfWidget(usePlugins(), widget.kind)
  const [pin, setPin] = useState(() => pinOf(widget.config) ?? '')
  const params = { path: { id: widget.id } }
  const group = groupOf(widget)
  // A group stays to be chosen when its last bookmark is gone.
  const choices = group && !groups.includes(group) ? [...groups, group] : groups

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

    const form = new FormData(event.currentTarget)
    const { group: _, ...others } = widget.config
    const pinned = withPin(known === 'bookmarks' ? others : widget.config, pin)
    const config = known ? configOf(known, pinned, display) : pinned
    const chosen = textOf(form, 'group')

    void finish(
      run(() =>
        createBrowserClient().PUT('/api/v1/widgets/{id}', {
          params,
          body: {
            title: textOf(form, 'title'),
            config: chosen === ALL_GROUPS ? config : { ...config, group: chosen },
          },
        }),
      ),
    )
  }

  return (
    <Dialog title="Edit widget" onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={submit}>
        <Field
          label="Title"
          name="title"
          defaultValue={widget.title}
          maxLength={100}
          autoComplete="off"
          required
        />
        {widget.kind === 'bookmarks' && (
          <SelectField
            label="Bookmarks"
            name="group"
            defaultValue={group ?? ALL_GROUPS}
            options={[
              { value: ALL_GROUPS, label: 'All groups' },
              ...choices.map((name) => ({ value: name, label: name })),
            ]}
          />
        )}
        {known ? (
          <DisplaySettings
            kind={known}
            connectors={connectors}
            display={display}
            onDisplay={setDisplay}
            pin={pin}
            onPin={setPin}
          />
        ) : (
          owner && (
            <PinnedConnector about={owner.id} connectors={connectors} pin={pin} onPin={setPin} />
          )
        )}
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <SubmitButton busy={busy && !asked}>Save</SubmitButton>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
          <span className="ml-auto">
            <DeleteButton
              what="widget"
              busy={busy}
              asked={asked}
              onAsk={() => setAsked(true)}
              onDelete={() =>
                void finish(
                  run(() => createBrowserClient().DELETE('/api/v1/widgets/{id}', { params })),
                )
              }
            />
          </span>
        </div>
      </form>
    </Dialog>
  )
}
