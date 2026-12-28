import { EyeOff } from 'lucide-react'
import { useId, useState, type FormEvent } from 'react'
import { Link } from 'react-router'

import {
  createBrowserClient,
  type EmbedBody,
  type EmbedSettings,
  type PluginField,
} from '~/api/client'
import { Dialog } from '~/components/dialog'
import { Field, MessageNotice, SubmitButton, textOf, type Message } from '~/components/form'
import { SelectField } from '~/components/form-select'
import { SwitchField } from '~/components/form-switch'
import { readFields, SchemaFields } from '~/components/plugins/schema-form'
import {
  embedChoices,
  embedInfo,
  isLoaded,
  metricsOf,
  parseOrigins,
  sourcesOf,
  type EmbedDraft,
  type EmbedInfo,
  type EmbedsData,
} from '~/lib/embeds'
import { groupBookmarks } from '~/lib/overview'
import { pagePath } from '~/lib/plugins'
import { usePlugins } from '~/lib/plugins-context'
import { useApi } from '~/lib/use-api'

const ALL_GROUPS = ''
/** What the names of the fields of a plugin begin with in the form. */
const FIELDS = 'fields.'
const NAMED = ['group_name', 'query_id', 'show_names', 'show_links', 'show_alert_names']

interface EmbedDialogProps {
  /** The embed to change, or null for a new one. */
  embed: EmbedBody | null
  /** What a new one starts with. */
  draft?: EmbedDraft | null
  data: EmbedsData
  onClose: () => void
  onSaved: (embed: EmbedBody) => void
}

export function EmbedDialog({ embed, draft, data, onClose, onSaved }: EmbedDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const plugins = usePlugins()
  const [kind, setKind] = useState<string>(embed?.kind ?? draft?.kind ?? 'system_health')
  const [chosen, setChosen] = useState(embed?.source_id ?? draft?.source ?? '')
  const info = embedInfo(kind, plugins)
  const about = info?.source
  const reveal = info?.reveal
  const found = sourcesOf(kind, data, plugins)
  // What it is about may be gone. Then nothing else is chosen without anyone saying so.
  const missing = embed?.kind === kind && !!embed.source_id && !found.some(isIt(embed.source_id))
  const source = found.find(isIt(chosen))?.id ?? (missing ? embed.source_id! : (found[0]?.id ?? ''))
  const metrics = kind === 'grafana_metric' ? metricsOf(data.connectors, source) : []
  const unknown = !!about && !isLoaded(kind, data, plugins)
  const lacking = !!about && found.length === 0 && !missing
  const [metric, setMetric] = useState(embed?.config.query_id ?? '')
  // Null until someone types a title, which no suggestion may replace then.
  const [title, setTitle] = useState(embed?.title ?? null)
  // The same goes for a metric that the connector no longer reads.
  const kept = embed?.source_id === source ? embed.config.query_id : undefined
  const measured = metrics.find(isIt(metric)) ?? (kept && metric === kept ? undefined : metrics[0])

  /** What it is called unless someone knows better. */
  const suggestion =
    kind === 'bookmark_status'
      ? found.find(isIt(source))?.name
      : kind === 'grafana_metric'
        ? measured?.title
        : info?.title

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    setMessage(null)

    const form = new FormData(event.currentTarget)
    const label = textOf(form, 'badge_label').trim()
    const group = textOf(form, 'group')
    const body: EmbedSettings = {
      title: textOf(form, 'title'),
      enabled: form.has('enabled'),
      allowed_origins: parseOrigins(textOf(form, 'origins')),
      ...(about && { source_id: source }),
      ...(!info && embed?.source_id && { source_id: embed.source_id }),
      config: {
        ...(label && { badge_label: label }),
        ...(kind === 'bookmarks' && group !== ALL_GROUPS && { group_name: group }),
        ...(kind === 'grafana_metric' && { query_id: textOf(form, 'metric') }),
        ...(reveal && form.has(reveal.option) && { [reveal.option]: true }),
        // Without its plugin, what an embed shows stays as it is.
        ...(info ? info.fields && configFrom(form, info.fields) : embed?.config),
      },
    }
    const client = createBrowserClient()
    const outcome = await run(() =>
      embed
        ? client.PUT('/api/v1/embeds/{id}', { params: { path: { id: embed.id } }, body })
        : client.POST('/api/v1/embeds', { body: { kind, ...body } }),
    )

    if (outcome?.ok) {
      onSaved(outcome.data)
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={embed ? 'Edit embed' : 'New embed'} wide onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void save(event)}>
        <div className="grid gap-1.5">
          {embed ? (
            <p className="text-sm">{info?.title ?? kind}</p>
          ) : (
            <SelectField
              label="What it shows"
              value={kind}
              onChange={({ currentTarget }) => setKind(currentTarget.value)}
              options={embedChoices(plugins).map((choice) => ({
                value: choice.kind,
                label: choice.title,
              }))}
            />
          )}
          <p className="text-xs text-muted-foreground">
            {info?.summary ?? 'The plugin for it is not there. It shows nothing until it is back.'}
          </p>
        </div>

        {lacking ? (
          unknown ? (
            <Unknown />
          ) : (
            <Lacking about={about} />
          )
        ) : (
          <div className="grid gap-4 sm:grid-cols-2">
            {about && (
              <SelectField
                label={about === 'bookmark' ? 'Bookmark' : 'Connector'}
                value={source}
                onChange={({ currentTarget }) => setChosen(currentTarget.value)}
                options={[
                  ...(missing
                    ? [{ value: source, label: unknown ? 'As before' : 'No longer there' }]
                    : []),
                  ...found.map(({ id, name }) => ({ value: id, label: name })),
                ]}
              />
            )}
            {kind === 'grafana_metric' && (
              <Metrics
                metrics={metrics}
                kept={kept}
                value={measured?.id ?? metric}
                onChange={setMetric}
              />
            )}
            {kind === 'bookmarks' && (
              <Groups data={data} group={embed?.config.group_name ?? draft?.group ?? ''} />
            )}
            <Field
              label="Title"
              name="title"
              value={title ?? suggestion ?? ''}
              onChange={({ currentTarget }) => setTitle(currentTarget.value)}
              maxLength={100}
              autoComplete="off"
              required
            />
            {/* Without its plugin, nothing of what it shows can be changed. */}
            {info && (
              <Field
                label="Left side of the badge"
                name="badge_label"
                defaultValue={embed?.config.badge_label}
                placeholder="As usual"
                maxLength={60}
                autoComplete="off"
              />
            )}
          </div>
        )}

        {info && (
          <Privacy key={kind} info={info} config={embed?.kind === kind ? embed.config : {}} />
        )}
        <Origins origins={embed?.allowed_origins ?? []} />
        <SwitchField
          label="Turned on"
          name="enabled"
          defaultChecked={embed?.enabled ?? true}
          hint="Whoever has the address sees it, without signing in. While it is off there is nothing at that address."
        />
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <SubmitButton busy={busy} disabled={lacking}>
            {embed ? 'Save' : 'Create'}
          </SubmitButton>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  )
}

const isIt = (wanted: string) => (candidate: { id: string }) => candidate.id === wanted

/** What it could be about was not loaded, which is not the same as nothing. */
function Unknown() {
  return (
    <div className="lein-notice lein-notice-danger" role="alert">
      <b>What it could be about could not be loaded</b>
      Close this and try again.
    </div>
  )
}

/** There is nothing yet that it could be about. */
function Lacking({ about }: { about: string }) {
  return about === 'bookmark' ? (
    <div className="lein-notice">
      <b>There are no bookmarks yet</b>
      <span>
        Add one on the <Link to="/">overview</Link> first.
      </span>
    </div>
  ) : (
    <div className="lein-notice">
      <b>Nothing is connected yet that it could show</b>
      <span>
        <Link to={pagePath(about)}>Add a connector</Link> first.
      </span>
    </div>
  )
}

interface MetricsProps {
  metrics: { id: string; title: string }[]
  /** The one that was saved, which may be gone. */
  kept?: string
  value: string
  onChange: (id: string) => void
}

function Metrics({ metrics, kept, value, onChange }: MetricsProps) {
  const options = metrics.map(({ id, title }) => ({ value: id, label: title }))
  const gone = kept && !metrics.some(isIt(kept)) ? [{ value: kept, label: 'No longer there' }] : []

  return (
    <SelectField
      label="Metric"
      name="metric"
      value={value}
      onChange={({ currentTarget }) => onChange(currentTarget.value)}
      options={
        options.length + gone.length > 0
          ? [...options, ...gone]
          : [{ value: '', label: 'This connector reads no metrics' }]
      }
      required
    />
  )
}

function Groups({ data, group }: { data: EmbedsData; group: string }) {
  const names = groupBookmarks(data.bookmarks ?? []).map(([name]) => name)
  // A group stays to be chosen when its last bookmark is gone.
  const choices = group && !names.includes(group) ? [...names, group] : names

  return (
    <SelectField
      label="Bookmarks"
      name="group"
      defaultValue={group}
      options={[
        { value: ALL_GROUPS, label: 'All groups' },
        ...choices.map((name) => ({ value: name, label: name })),
      ]}
    />
  )
}

/** Says what strangers do not get to see, and offers what can be shown to them all the same. */
function Privacy({ info, config }: { info: EmbedInfo; config: EmbedBody['config'] }) {
  const { hidden, reveal, fields = [] } = info

  return (
    <fieldset className="grid gap-3 rounded-(--radius) border border-border p-4">
      <legend className="px-1 text-sm">What strangers see</legend>
      <p className="flex items-start gap-2 text-xs text-muted-foreground">
        <EyeOff size={14} className="mt-0.5 shrink-0" aria-hidden />
        <span>
          <b className="font-medium text-foreground">Always hidden:</b> {hidden}.
        </span>
      </p>
      {reveal && (
        <SwitchField
          label={reveal.label}
          name={reveal.option}
          defaultChecked={config[reveal.option] ?? false}
          hint={`Hidden unless you turn this on. ${reveal.hint}`}
        />
      )}
      <SchemaFields
        fields={fields}
        values={{ ...config, ...config.fields }}
        prefix={FIELDS}
        fresh={Object.keys(config).length === 0}
      />
    </fieldset>
  )
}

const isNamed = ([name]: [string, unknown]) => NAMED.includes(name)

/** The fields of a plugin's kind. Some have a place of their own in the config, for all kinds. */
function configFrom(form: FormData, fields: PluginField[]): EmbedBody['config'] {
  const values = Object.entries(readFields(form, fields, FIELDS))
  const others = values.filter((entry) => !isNamed(entry))

  return {
    ...Object.fromEntries(values.filter(isNamed)),
    ...(others.length > 0 && { fields: Object.fromEntries(others) }),
  }
}

function Origins({ origins }: { origins: string[] }) {
  const id = useId()

  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-sm">
        Sites that may show it
      </label>
      <textarea
        id={id}
        name="origins"
        className="lein-field min-h-0!"
        rows={2}
        defaultValue={origins.join('\n')}
        placeholder="https://notes.example.com"
        aria-describedby={`${id}-hint`}
        spellCheck={false}
      />
      <p id={`${id}-hint`} className="text-xs text-muted-foreground">
        One on each line, with http:// or https:// and without a path. Empty means any site.
        Browsers go by this for frames. It does not keep anyone from opening the address itself, or
        the badge.
      </p>
    </div>
  )
}
