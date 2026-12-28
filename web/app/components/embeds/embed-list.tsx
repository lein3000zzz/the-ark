import { Eye, Globe, Pencil, RefreshCw, Trash2 } from 'lucide-react'
import { useState, type ReactNode } from 'react'

import { createBrowserClient, type EmbedBody } from '~/api/client'
import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import {
  describeOrigins,
  describeSource,
  embedInfo,
  settingsOf,
  type EmbedsData,
} from '~/lib/embeds'
import { usePlugins } from '~/lib/plugins-context'
import { useApi } from '~/lib/use-api'

interface EmbedListProps {
  embeds: EmbedBody[]
  data: EmbedsData
  /** The ID of the one in the preview. */
  selected: string | undefined
  onSelect: (id: string) => void
  onEdit: (id: string) => void
  onChanged: () => void
}

type Asked = { what: 'rotate' | 'delete'; embed: EmbedBody } | null

export function EmbedList({ embeds, data, selected, onSelect, onEdit, onChanged }: EmbedListProps) {
  const [asked, setAsked] = useState<Asked>(null)
  const plugins = usePlugins()

  return (
    <>
      <ul className="grid gap-3">
        {embeds.map((embed) => (
          <li
            key={embed.id}
            className={`lein-box grid grid-cols-[minmax(0,1fr)] gap-3 p-4 ${
              embed.id === selected ? 'border-foreground' : ''
            }`}
          >
            <Entry
              embed={embed}
              kindTitle={embedInfo(embed.kind, plugins)?.title ?? embed.kind}
              source={describeSource(embed, data, plugins)}
              selected={embed.id === selected}
              onSelect={() => onSelect(embed.id)}
              onChanged={onChanged}
            >
              <Action label={`Edit ${embed.title}`} onClick={() => onEdit(embed.id)}>
                <Pencil size={13} aria-hidden />
              </Action>
              <Action
                label={`New address for ${embed.title}`}
                onClick={() => setAsked({ what: 'rotate', embed })}
              >
                <RefreshCw size={13} aria-hidden />
              </Action>
              <Action
                label={`Delete ${embed.title}`}
                onClick={() => setAsked({ what: 'delete', embed })}
              >
                <Trash2 size={13} aria-hidden />
              </Action>
            </Entry>
          </li>
        ))}
      </ul>
      {asked && (
        <ConfirmDialog
          what={asked.what}
          embed={asked.embed}
          onClose={() => setAsked(null)}
          onDone={onChanged}
        />
      )}
    </>
  )
}

interface EntryProps {
  embed: EmbedBody
  /** What its kind is called. */
  kindTitle: string
  /** What it is about, or null if that is gone. */
  source: string | null
  selected: boolean
  onSelect: () => void
  onChanged: () => void
  children: ReactNode
}

function Entry({ embed, kindTitle, source, selected, onSelect, onChanged, children }: EntryProps) {
  const { busy, run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)
  const { id, title, enabled, allowed_origins } = embed

  async function toggle() {
    const outcome = await run(() =>
      createBrowserClient().PUT('/api/v1/embeds/{id}', {
        params: { path: { id } },
        body: { ...settingsOf(embed), enabled: !enabled },
      }),
    )

    setFailure(outcome && !outcome.ok ? outcome.message : null)

    if (outcome?.ok) {
      onChanged()
    }
  }

  return (
    <>
      <div className="flex items-start justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <h2 className="truncate text-sm font-medium" title={title}>
            {title}
          </h2>
          <p className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
            <span className="lein-chip">{kindTitle}</span>
            {source === null ? (
              <span className="text-destructive">What it is about is gone</span>
            ) : (
              source
            )}
          </p>
        </div>
        <label className="flex shrink-0 items-center gap-2 text-xs text-muted-foreground">
          {enabled ? 'On' : 'Off'}
          <input
            type="checkbox"
            // A checkbox says by itself whether it is on, and must not say it twice.
            // oxlint-disable-next-line jsx-a11y/role-has-required-aria-props
            role="switch"
            className="lein-switch"
            aria-label={`${title} is turned on`}
            checked={enabled}
            aria-busy={busy}
            onChange={() => void toggle()}
          />
        </label>
      </div>
      {failure && (
        <p className="text-xs text-destructive" role="alert">
          {failure}
        </p>
      )}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <p
          className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground"
          title={allowed_origins.join('\n')}
        >
          <Globe size={12} className="shrink-0" aria-hidden />
          <span className="truncate">{describeOrigins(allowed_origins)}</span>
        </p>
        <div className="flex flex-wrap gap-1">
          <button
            type="button"
            className="lein-button lein-button-small"
            aria-pressed={selected}
            aria-label={`Preview ${title}`}
            onClick={onSelect}
          >
            <Eye size={13} aria-hidden />
            Preview
          </button>
          {children}
        </div>
      </div>
    </>
  )
}

interface ActionProps {
  label: string
  onClick: () => void
  children: ReactNode
}

function Action({ label, onClick, children }: ActionProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-quiet lein-button-icon lein-button-small"
      aria-label={label}
      title={label}
      onClick={onClick}
    >
      {children}
    </button>
  )
}

interface ConfirmDialogProps {
  what: 'rotate' | 'delete'
  embed: EmbedBody
  onClose: () => void
  onDone: () => void
}

const CONFIRM = {
  rotate: {
    title: 'New address',
    text: 'gets a new address. The old one stops working at once, also for pages that have it open, so every page that shows it needs the new one.',
    button: 'Make a new address',
  },
  delete: {
    title: 'Delete embed',
    text: 'goes away, and pages that show it are left with an empty frame.',
    button: 'Delete',
  },
}

/** Asks before the pages that show an embed are cut off. */
function ConfirmDialog({ what, embed, onClose, onDone }: ConfirmDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const { title, text, button } = CONFIRM[what]
  const params = { path: { id: embed.id } }

  async function confirm() {
    setMessage(null)

    const client = createBrowserClient()
    const outcome =
      what === 'rotate'
        ? await run(() => client.POST('/api/v1/embeds/{id}/rotate', { params }))
        : await run(() => client.DELETE('/api/v1/embeds/{id}', { params }))

    // Someone else may have deleted it already.
    if (outcome?.ok || outcome?.status === 404) {
      onDone()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={title} onClose={onClose}>
      <div className="grid gap-4">
        <p className="text-sm">
          <b className="font-medium">{embed.title}</b> {text}
        </p>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            className="lein-button lein-button-danger"
            aria-busy={busy}
            onClick={() => void confirm()}
          >
            {button}
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </div>
    </Dialog>
  )
}
