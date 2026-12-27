import { useMemo, type ReactNode } from 'react'

import type { EmbedView } from '~/api/client'
import { Sparkline } from '~/components/charts/sparkline'
import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { ExternalLink } from '~/components/external-link'
import { Meter } from '~/components/meter'
import { StateChip } from '~/components/state-chip'
import { Counts } from '~/components/widgets/connector-overview'
import { isLow } from '~/lib/cliproxy'
import { formatLatency, formatTime } from '~/lib/health'
import { formatIn, formatPercent, formatUntil } from '~/lib/units'
import { useNow } from '~/lib/use-now'

const CHART_HEIGHT = 120
const HOUR = 60 * 60

type Part<Name extends keyof EmbedView> = NonNullable<EmbedView[Name]>

/**
 * An embed in one small box: what the API lets strangers know, and nothing around it. While the
 * API does not answer, it says so, as what is shown may be long over.
 */
export function EmbedCard({ view, lost = false }: { view: EmbedView; lost?: boolean }) {
  const { title, status, updated_at } = view

  return (
    <section
      className="lein-box grid grid-cols-[minmax(0,1fr)] gap-4 p-4"
      aria-labelledby="embed-title"
    >
      <header className="flex items-center justify-between gap-3">
        <h1 id="embed-title" className="min-w-0 truncate text-sm font-medium" title={title}>
          {title}
        </h1>
        {/* Only the state is announced, not every new number. */}
        <output>
          <StateChip status={lost ? 'unknown' : status} />
        </output>
      </header>
      {lost && (
        <p className="text-xs text-destructive">The Ark does not answer. This was the last.</p>
      )}
      {contentOf(view) ?? <p className="text-sm text-muted-foreground">{explain(status)}</p>}
      {updated_at && (
        <p className="text-xs text-muted-foreground">
          Updated at <time dateTime={updated_at}>{formatTime(updated_at)}</time>
        </p>
      )}
    </section>
  )
}

/** In place of an embed that is not there. It does not say whether there ever was one. */
export function EmbedMissing({ gone }: { gone: boolean }) {
  return (
    <section className="lein-box grid gap-1 p-4" aria-label="The Ark">
      <h1 className="text-sm font-medium">{gone ? 'Not available' : 'No answer'}</h1>
      <p className="text-sm text-muted-foreground">
        {gone ? 'There is no widget at this address.' : 'This widget comes back by itself.'}
      </p>
    </section>
  )
}

const explain = (status: EmbedView['status']): string =>
  status === 'error' ? 'There was no answer the last time.' : 'Nothing is known yet.'

function contentOf(view: EmbedView): ReactNode {
  if (view.system_health) {
    return <Health health={view.system_health} />
  }

  if (view.bookmarks) {
    return <Bookmarks bookmarks={view.bookmarks} alone={view.kind === 'bookmark_status'} />
  }

  if (view.proxmox) {
    return <Proxmox cluster={view.proxmox} />
  }

  if (view.tailscale) {
    return <Tailscale tailnet={view.tailscale} />
  }

  if (view.grafana_alerts) {
    return <Alerts alerts={view.grafana_alerts} />
  }

  if (view.grafana_metric) {
    return <Metric metric={view.grafana_metric} updatedAt={view.updated_at} />
  }

  return view.cliproxy ? <Proxy proxy={view.cliproxy} updatedAt={view.updated_at} /> : null
}

function Health({ health }: { health: Part<'system_health'> }) {
  return (
    <dl className="lein-facts">
      <div>
        <dt>Database</dt>
        <dd>{health.database === 'up' ? 'Up' : 'Down'}</dd>
      </div>
    </dl>
  )
}

interface TrendProps {
  label: string
  times: number[]
  values: (number | null)[]
}

/** The last hour as a line, once there is enough of it for one. */
function Trend({ label, times, values }: TrendProps) {
  const data = useMemo(() => ({ times, values }), [times, values])

  return (
    times.length > 1 &&
    values.some((value) => value !== null) && (
      <div className="grid gap-1">
        <span className="text-xs text-muted-foreground">{label}</span>
        <Sparkline data={data} label={label} />
      </div>
    )
  )
}

function Bookmarks({ bookmarks, alone }: { bookmarks: Part<'bookmarks'>; alone: boolean }) {
  const { items, total, up, checked } = bookmarks

  if (items.length === 0) {
    return <p className="text-sm text-muted-foreground">There are no bookmarks.</p>
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-3">
      {!alone && checked > 0 && (
        <p className="text-sm tabular-nums">
          {up} of {checked} up
        </p>
      )}
      <ul className="divide-y divide-border">
        {items.map((item, index) => (
          // Two bookmarks can have the same title, and they come in their order.
          // oxlint-disable-next-line react/no-array-index-key
          <li key={`${item.title} ${index}`} className="grid gap-2 py-3 first:pt-0 last:pb-0">
            <Bookmark bookmark={item} alone={alone} />
          </li>
        ))}
      </ul>
      {total > items.length && (
        <p className="text-xs text-muted-foreground">And {total - items.length} more.</p>
      )}
    </div>
  )
}

function Bookmark({
  bookmark: { title, status, latency_ms, availability_pct, times, latencies, url },
  alone,
}: {
  bookmark: Part<'bookmarks'>['items'][number]
  alone: boolean
}) {
  const facts = [
    latency_ms !== null && formatLatency(latency_ms),
    // As it comes: rounded up to 100 it would hide an outage.
    availability_pct !== null && `${availability_pct}% of the last checks answered`,
  ].filter(Boolean)

  return (
    <>
      <div className="flex items-center justify-between gap-3">
        <span className="min-w-0 truncate text-sm">
          {url ? <ExternalLink to={url}>{title}</ExternalLink> : title}
        </span>
        {/* A single one has its state at the top. */}
        {!alone && status !== 'unknown' && <StateChip status={status} />}
      </div>
      {facts.length > 0 && (
        <p className="text-xs text-muted-foreground tabular-nums">{facts.join(' · ')}</p>
      )}
      <Trend label="Latency" times={times} values={latencies} />
    </>
  )
}

/** Meters for what is known. */
function Usage({
  usage: { cpu_pct, mem_pct, disk_pct },
  name,
}: {
  usage: { cpu_pct: number | null; mem_pct: number | null; disk_pct: number | null }
  name?: string
}) {
  const meters = [
    { label: 'CPU', percent: cpu_pct },
    { label: 'Memory', percent: mem_pct },
    { label: 'Disk', percent: disk_pct },
  ]

  return (
    <div className="grid grid-cols-[repeat(auto-fit,minmax(6rem,1fr))] gap-3">
      {meters.map(
        ({ label, percent }) =>
          percent !== null && (
            <Meter
              key={label}
              label={label}
              name={name && `${label} of ${name}`}
              percent={percent}
            />
          ),
      )}
    </div>
  )
}

function Proxmox({ cluster }: { cluster: Part<'proxmox'> }) {
  const { nodes = [], times, cpu, mem } = cluster

  return (
    <>
      <Usage usage={cluster} />
      <Counts
        counts={[
          { label: 'Nodes', value: `${cluster.nodes_online} / ${cluster.nodes_total}` },
          { label: 'VMs', value: `${cluster.vms_running} / ${cluster.vms_total}` },
          { label: 'LXCs', value: `${cluster.lxcs_running} / ${cluster.lxcs_total}` },
        ]}
      />
      <div className="grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-3">
        <Trend label="CPU in the last hour" times={times} values={cpu} />
        <Trend label="Memory in the last hour" times={times} values={mem} />
      </div>
      {nodes.length > 0 && (
        <ul className="divide-y divide-border border-t border-border">
          {nodes.map((node, index) => (
            // What looks like an address is left out of a name, so two can be the same.
            // oxlint-disable-next-line react/no-array-index-key
            <li key={`${node.name} ${index}`} className="grid gap-2 py-3 last:pb-0">
              <div className="flex items-center justify-between gap-3 text-sm">
                <span className="min-w-0 truncate">{node.name}</span>
                {!node.online && <span className="text-xs text-destructive">Offline</span>}
              </div>
              <Usage usage={node} name={node.name} />
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

function Tailscale({ tailnet }: { tailnet: Part<'tailscale'> }) {
  const { devices_online, devices_total, exit_nodes_online, key_health, times, online } = tailnet

  return (
    <>
      <Counts
        counts={[
          { label: 'Devices online', value: `${devices_online} / ${devices_total}` },
          { label: 'Exit nodes online', value: exit_nodes_online },
          {
            label: 'Keys',
            value:
              key_health === 'ok' ? (
                'Fine'
              ) : (
                <span className="text-destructive">Expired or about to</span>
              ),
          },
        ]}
      />
      <Trend label="Devices online in the last hour" times={times} values={online} />
    </>
  )
}

function Alerts({
  alerts: { firing, pending, ok, names = [] },
}: {
  alerts: Part<'grafana_alerts'>
}) {
  return (
    <>
      <Counts
        counts={[
          {
            label: 'Firing',
            value: <span className={firing ? 'text-destructive' : ''}>{firing ?? '–'}</span>,
          },
          { label: 'Pending', value: pending ?? '–' },
          { label: 'Fine', value: ok ?? '–' },
        ]}
      />
      {names.length > 0 && (
        <ul className="grid gap-1 text-sm" aria-label="Alerts that fire">
          {names.map((name) => (
            <li key={name} className="break-words text-destructive">
              {name}
            </li>
          ))}
        </ul>
      )}
    </>
  )
}

function Metric({
  metric: { title, unit, value, timestamps, values },
  updatedAt,
}: {
  metric: Part<'grafana_metric'>
  updatedAt: string | null
}) {
  const format = formatIn(unit)
  const data = useMemo(() => ({ times: timestamps, values }), [timestamps, values])
  const to = updatedAt ? Date.parse(updatedAt) / 1000 : (timestamps.at(-1) ?? 0)

  return (
    <>
      <p className="text-2xl tabular-nums">{value === null ? '–' : format(value)}</p>
      {timestamps.length > 0 && (
        <TimeSeriesChart
          label={`${title}, times in UTC`}
          data={data}
          from={to - HOUR}
          to={to}
          format={format}
          height={CHART_HEIGHT}
        />
      )}
    </>
  )
}

function Proxy({ proxy, updatedAt }: { proxy: Part<'cliproxy'>; updatedAt: string | null }) {
  const { in_flight, accounts_healthy, accounts_total, quota_remaining_pct, quotas } = proxy
  const now = useNow(updatedAt ?? '')

  return (
    <>
      <Counts
        counts={[
          { label: 'In flight', value: in_flight ?? '–' },
          {
            label: 'Accounts',
            value: accounts_total === null ? '–' : `${accounts_healthy ?? '–'} / ${accounts_total}`,
          },
          {
            label: 'Least quota left',
            value: quota_remaining_pct === null ? '–' : formatPercent(quota_remaining_pct),
          },
        ]}
      />
      {quotas.length > 0 && (
        <div className="grid grid-cols-[repeat(auto-fit,minmax(9rem,1fr))] gap-3">
          {quotas.map((quota, index) => {
            const until = formatUntil(quota.resets_at, now)

            return (
              <Meter
                // oxlint-disable-next-line react/no-array-index-key
                key={`${quota.provider} ${index}`}
                label={quota.provider}
                percent={quota.remaining_pct}
                of="left"
                detail={until ? `resets ${until}` : undefined}
                alarm={isLow(quota)}
              />
            )
          })}
        </div>
      )}
    </>
  )
}
