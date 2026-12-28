import { useMemo, type ReactNode } from 'react'

import type { EmbedView } from '~/api/client'
import { TimeSeriesChart } from '~/components/charts/time-series-chart'
import { Meter } from '~/components/meter'
import { BlockRenderer } from '~/components/plugins/block-renderer'
import { Counts } from '~/components/widgets/connector-overview'
import { isLow } from '~/lib/cliproxy'
import { formatIn, formatPercent, formatUntil } from '~/lib/units'
import { useNow } from '~/lib/use-now'

import { Trend } from './trend'

const CHART_HEIGHT = 120
const HOUR = 60 * 60

type Part<Name extends keyof EmbedView> = NonNullable<EmbedView[Name]>

/** What is on an embed of a kind, or null while nothing is known. */
export type EmbedContent = (view: EmbedView) => ReactNode

/** The kinds of the plugins that this app knows. Those of all others come with what to show. */
export const OWN_EMBEDS: Record<string, EmbedContent> = {
  proxmox_overview: ({ proxmox }) => proxmox && <Proxmox cluster={proxmox} />,
  tailscale_overview: ({ tailscale }) => tailscale && <Tailscale tailnet={tailscale} />,
  grafana_alerts: ({ grafana_alerts }) => grafana_alerts && <Alerts alerts={grafana_alerts} />,
  grafana_metric: ({ grafana_metric, updated_at }) =>
    grafana_metric && <Metric metric={grafana_metric} updatedAt={updated_at} />,
  cliproxy_overview: ({ cliproxy, updated_at }) =>
    cliproxy && <Proxy proxy={cliproxy} updatedAt={updated_at} />,
}

/** What is on an embed that a plugin brings, or null while nothing is known. */
export function pluginContent(view: EmbedView): ReactNode {
  const own = Object.hasOwn(OWN_EMBEDS, view.kind) ? OWN_EMBEDS[view.kind] : undefined

  if (own) {
    return own(view)
  }

  if (view.blocks && view.blocks.length > 0) {
    return <BlockRenderer blocks={view.blocks} compact />
  }

  return view.plugin_data ? <Data data={view.plugin_data} /> : null
}

/** What a plugin says without saying how to show it: what can be written on one line. */
function Data({ data }: { data: Part<'plugin_data'> }) {
  const facts = Object.entries(data).filter(([, value]) =>
    ['string', 'number', 'boolean'].includes(typeof value),
  )

  return (
    <dl className="lein-facts">
      {facts.map(([name, value]) => (
        <div key={name}>
          <dt>{name.replaceAll('_', ' ')}</dt>
          <dd>{typeof value === 'boolean' ? (value ? 'Yes' : 'No') : String(value)}</dd>
        </div>
      ))}
    </dl>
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
