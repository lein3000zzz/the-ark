import { Meter } from '~/components/meter'
import type { ProxmoxNode, ProxmoxStorage } from '~/lib/proxmox'
import { formatBytes, formatDuration, formatLoad, plural, share } from '~/lib/units'

interface NodesProps {
  nodes: ProxmoxNode[]
  storage: ProxmoxStorage[]
  /** The name of the node that a link led to. */
  focused: string | null
}

export function Nodes({ nodes, storage, focused }: NodesProps) {
  if (nodes.length === 0) {
    return null
  }

  return (
    <section className="grid gap-4" aria-labelledby="nodes-title">
      <h2 id="nodes-title" className="font-medium">
        Nodes
      </h2>
      <ul className="grid gap-5 md:grid-cols-2 xl:grid-cols-3">
        {nodes.map((node) => (
          <li
            key={node.name}
            className={`lein-box grid min-w-0 content-start gap-4 p-5 ${
              node.name === focused ? 'outline-2 outline-neon' : ''
            }`}
          >
            <Node node={node} pools={storage.filter((pool) => pool.node === node.name)} />
          </li>
        ))}
      </ul>
    </section>
  )
}

const amount = (used: number, total: number) => `${formatBytes(used)} of ${formatBytes(total)}`

function Node({ node, pools }: { node: ProxmoxNode; pools: ProxmoxStorage[] }) {
  const online = node.status === 'online'

  return (
    <>
      <header className="flex items-center justify-between gap-3">
        <h3 className="min-w-0 truncate font-medium">{node.name}</h3>
        <span
          className={`lein-chip shrink-0 ${
            online ? 'lein-chip-strong lein-chip-live' : 'border-destructive text-destructive'
          }`}
        >
          {online ? 'Online' : node.status === 'offline' ? 'Offline' : 'Unknown'}
        </span>
      </header>
      {online && (
        <>
          <Meter label="CPU" percent={node.cpu_pct} detail={plural(node.cpu_cores, 'thread')} />
          <Meter
            label="Memory"
            percent={share(node.mem_used, node.mem_total)}
            detail={amount(node.mem_used, node.mem_total)}
          />
          <Meter
            label="Root disk"
            percent={share(node.disk_used, node.disk_total)}
            detail={amount(node.disk_used, node.disk_total)}
          />
          <dl className="lein-facts">
            <div>
              <dt>Load</dt>
              {/* The node says nothing about itself to a token without Sys.Audit. */}
              <dd title="Over 1, 5 and 15 minutes" className="tabular-nums">
                {node.pve_version
                  ? [node.load1, node.load5, node.load15].map(formatLoad).join(' · ')
                  : '–'}
              </dd>
            </div>
            <div>
              <dt>Swap</dt>
              <dd>{node.swap_total > 0 ? amount(node.swap_used, node.swap_total) : 'None'}</dd>
            </div>
            <div>
              <dt>Uptime</dt>
              <dd>{formatDuration(node.uptime_sec)}</dd>
            </div>
            <div>
              <dt>Proxmox VE</dt>
              <dd>{node.pve_version || '–'}</dd>
            </div>
            <div>
              <dt>Kernel</dt>
              <dd>{node.kernel || '–'}</dd>
            </div>
            {node.cpu_model && (
              <div>
                <dt>Processor</dt>
                <dd>{node.cpu_model}</dd>
              </div>
            )}
          </dl>
        </>
      )}
      {pools.length > 0 && (
        <details className="lein-fold text-sm">
          <summary>{plural(pools.length, 'storage pool')}</summary>
          <ul className="grid gap-4 pt-4">
            {pools.map((pool) => (
              <li key={pool.storage}>
                <Pool pool={pool} />
              </li>
            ))}
          </ul>
        </details>
      )}
    </>
  )
}

function Pool({ pool }: { pool: ProxmoxStorage }) {
  const about = [pool.type, pool.shared && 'shared', pool.content.join(', ')].filter(Boolean)

  return (
    <div className="grid gap-1">
      {pool.status === 'available' ? (
        <Meter
          label={pool.storage}
          percent={share(pool.used_bytes, pool.total_bytes)}
          detail={amount(pool.used_bytes, pool.total_bytes)}
        />
      ) : (
        <p>
          {pool.storage} <span className="text-destructive">not available</span>
        </p>
      )}
      <p className="text-xs text-muted-foreground">{about.join(' · ')}</p>
    </div>
  )
}
