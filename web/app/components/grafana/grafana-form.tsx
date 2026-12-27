import { Plus, Trash2 } from 'lucide-react'
import { useId, useState } from 'react'

import type { ConnectorBody, SnapshotBody } from '~/api/client'
import { SecretField, type ConnectorForm } from '~/components/connectors/connector-dialog'
import { Field, textOf } from '~/components/form'
import { SwitchField } from '~/components/form-switch'
import {
  grafanaPayload,
  MAX_QUERIES,
  queriesOf,
  withIds,
  type GrafanaDatasource,
  type GrafanaQuery,
} from '~/lib/grafana'

export const GRAFANA_FORM: ConnectorForm = {
  kind: 'grafana',
  noun: 'Grafana',
  wide: true,
  fields: (connector, snapshot) => <GrafanaFields connector={connector} snapshot={snapshot} />,
  read(form) {
    const tag = textOf(form, 'dashboard_tag').trim()
    const queries = readQueries(form)

    return {
      config: {
        base_url: textOf(form, 'base_url').trim(),
        tls_skip_verify: form.has('tls_skip_verify'),
        starred_only: form.has('starred_only'),
        ...(tag && { dashboard_tag: tag }),
        ...(queries.length > 0 && { queries }),
      },
      secret: { service_account_token: textOf(form, 'service_account_token').trim() },
    }
  },
}

/** Every metric has all of the fields, so the first of each belong together, and so on. */
function readQueries(form: FormData): GrafanaQuery[] {
  const column = (name: string) =>
    form.getAll(name).map((value) => (typeof value === 'string' ? value.trim() : ''))
  const [ids, sources, expressions, units, legends] = [
    'query_id',
    'query_datasource',
    'query_expr',
    'query_unit',
    'query_legend',
  ].map(column)

  return withIds(
    column('query_title').map((title, index) => {
      const unit = units?.[index]
      const legend = legends?.[index]

      return {
        id: ids?.[index] ?? '',
        title,
        datasource_uid: sources?.[index] ?? '',
        expr: expressions?.[index] ?? '',
        ...(unit && { unit }),
        ...(legend && { legend }),
      }
    }),
  )
}

interface GrafanaFieldsProps {
  connector: ConnectorBody | null
  snapshot?: SnapshotBody | null
}

function GrafanaFields({ connector, snapshot }: GrafanaFieldsProps) {
  const config = connector?.config ?? {}
  const saved = connector?.has_secret ?? false

  return (
    <>
      <Field
        label="Address"
        name="base_url"
        type="url"
        pattern="[hH][tT][tT][pP][sS]?://.+"
        title="Starts with http:// or https://"
        defaultValue={typeof config.base_url === 'string' ? config.base_url : ''}
        placeholder="https://grafana.example.com"
        hint="With the path, if Grafana is not at the root of its host."
        maxLength={2048}
        autoComplete="off"
        required
      />
      <SecretField
        label="Service account token"
        name="service_account_token"
        saved={saved}
        placeholder="glsa_…"
        hint={
          saved
            ? 'Leave this empty to keep the saved token. Another address, or another choice about the certificate, needs it again.'
            : undefined
        }
      />
      <SwitchField
        label="Accept any certificate"
        name="tls_skip_verify"
        defaultChecked={config.tls_skip_verify === true}
        hint="Anyone between here and there could then read the token."
      />
      <Field
        label="Only dashboards with the tag"
        name="dashboard_tag"
        defaultValue={typeof config.dashboard_tag === 'string' ? config.dashboard_tag : ''}
        placeholder="All of them"
        maxLength={100}
        autoComplete="off"
      />
      <SwitchField
        label="Only starred dashboards"
        name="starred_only"
        defaultChecked={config.starred_only === true}
        hint="Those that the owner of the token has starred, which is the service account and not you."
      />
      <QueriesField
        saved={queriesOf(config)}
        sources={grafanaPayload(snapshot?.payload)?.datasources ?? []}
      />
    </>
  )
}

interface Row {
  key: number
  query?: GrafanaQuery
}

/** The metrics to read. What is typed stays in the inputs until the form is read. */
function QueriesField({ saved, sources }: { saved: GrafanaQuery[]; sources: GrafanaDatasource[] }) {
  const id = useId()
  const [rows, setRows] = useState<Row[]>(() => saved.map((query, key) => ({ key, query })))
  const [next, setNext] = useState(saved.length)
  const usual = sources.find(({ is_default }) => is_default) ?? sources[0]

  function add() {
    setRows([...rows, { key: next }])
    setNext(next + 1)
  }

  return (
    <fieldset className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3">
      <legend className="mb-1.5 text-sm">Metrics</legend>
      <p className="text-xs text-muted-foreground">
        Up to {MAX_QUERIES} numbers, each from an expression as Prometheus takes it. Every one gets
        a chart, and a history here.
      </p>
      {sources.length > 0 ? (
        <>
          <datalist id={`${id}-sources`}>
            {sources.map(({ uid, name, type }) => (
              <option key={uid} value={uid}>
                {name} ({type})
              </option>
            ))}
          </datalist>
          <p className="flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
            Data sources there are:
            {sources.map(({ uid, name, type }) => (
              <span key={uid} title={type}>
                {name} <code className="lein-code">{uid}</code>
              </span>
            ))}
          </p>
        </>
      ) : (
        <p className="text-xs text-muted-foreground">
          The UID of a data source is in the address of its page in Grafana. If the token may list
          them, they are suggested here once Grafana was read.
        </p>
      )}
      {rows.map(({ key, query }, index) => (
        <fieldset
          key={key}
          className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-3 rounded-(--radius) border border-border p-3"
          aria-label={`Metric ${index + 1}`}
        >
          <input type="hidden" name="query_id" value={query?.id ?? ''} />
          <div className="grid gap-3 sm:grid-cols-[2fr_2fr_1fr]">
            <Field
              label="Title"
              name="query_title"
              defaultValue={query?.title}
              placeholder="CPU"
              maxLength={100}
              autoComplete="off"
              required
            />
            <Field
              label="Data source UID"
              name="query_datasource"
              list={sources.length > 0 ? `${id}-sources` : undefined}
              defaultValue={query?.datasource_uid ?? usual?.uid}
              maxLength={100}
              autoComplete="off"
              autoCapitalize="off"
              required
            />
            <Field
              label="Unit"
              name="query_unit"
              defaultValue={query?.unit}
              placeholder="%"
              maxLength={20}
              autoComplete="off"
              autoCapitalize="off"
            />
          </div>
          <Expression query={query} />
          <div className="flex items-end gap-3">
            <div className="min-w-0 flex-1">
              <Field
                label="Legend"
                name="query_legend"
                defaultValue={query?.legend}
                placeholder="{{instance}}"
                maxLength={200}
                autoComplete="off"
                autoCapitalize="off"
              />
            </div>
            <button
              type="button"
              className="lein-button lein-button-icon"
              aria-label={`Remove metric ${index + 1}`}
              onClick={() => setRows(rows.filter((row) => row.key !== key))}
            >
              <Trash2 size={14} aria-hidden />
            </button>
          </div>
        </fieldset>
      ))}
      {rows.length < MAX_QUERIES && (
        <button
          type="button"
          className="lein-button lein-button-small justify-self-start"
          onClick={add}
        >
          <Plus size={13} aria-hidden />
          Add metric
        </button>
      )}
    </fieldset>
  )
}

function Expression({ query }: { query?: GrafanaQuery }) {
  const id = useId()

  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-sm">
        Expression
      </label>
      <textarea
        id={id}
        className="lein-field min-h-16! font-mono text-xs"
        name="query_expr"
        defaultValue={query?.expr}
        placeholder={'100 - avg(rate(node_cpu_seconds_total{mode="idle"}[5m])) * 100'}
        maxLength={4000}
        rows={2}
        autoComplete="off"
        autoCapitalize="off"
        spellCheck={false}
        required
      />
    </div>
  )
}
