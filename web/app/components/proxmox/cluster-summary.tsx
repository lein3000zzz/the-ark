import { Meter } from '~/components/meter'
import type { ProxmoxSummary } from '~/lib/proxmox'
import { formatBytes } from '~/lib/units'

export function ClusterSummary({ summary }: { summary: ProxmoxSummary }) {
  const counts = [
    { label: 'Nodes online', part: summary.nodes_online, whole: summary.nodes_total },
    { label: 'VMs running', part: summary.vms_running, whole: summary.vms_total },
    { label: 'LXCs running', part: summary.lxcs_running, whole: summary.lxcs_total },
  ]

  return (
    <section className="lein-box grid gap-6 p-5 lg:grid-cols-[2fr_3fr]" aria-label="Cluster">
      <dl className="grid grid-cols-3 gap-4">
        {counts.map(({ label, part, whole }) => (
          <div key={label} className="flex flex-col-reverse justify-end">
            <dt className="text-xs text-muted-foreground">{label}</dt>
            <dd className="text-2xl tabular-nums">
              {part}
              <span className="text-base text-muted-foreground"> / {whole}</span>
            </dd>
          </div>
        ))}
      </dl>
      <div className="grid gap-4 sm:grid-cols-3">
        <Meter label="CPU" percent={summary.cpu_pct} />
        <Meter
          label="Memory"
          percent={summary.mem_pct}
          detail={`${formatBytes(summary.mem_used_bytes)} of ${formatBytes(summary.mem_total_bytes)}`}
        />
        <Meter
          label="Disk"
          percent={summary.disk_pct}
          detail={`${formatBytes(summary.disk_used_bytes)} of ${formatBytes(summary.disk_total_bytes)}`}
        />
      </div>
    </section>
  )
}
