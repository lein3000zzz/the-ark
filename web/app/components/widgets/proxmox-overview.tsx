import { Link } from 'react-router'

import { Meter } from '~/components/meter'
import { GuestMemory } from '~/components/proxmox/guest-memory'
import { connectorPath } from '~/lib/connector-page'
import {
  busiestGuests,
  distinctPools,
  guestKey,
  proxmoxSummary,
  TYPE_LABELS,
  type ProxmoxGuest,
  type ProxmoxNode,
  type ProxmoxPayload,
  type ProxmoxStorage,
  type ProxmoxSummary,
} from '~/lib/proxmox'
import { formatBytes, formatDuration, formatLoad, formatPercent, share } from '~/lib/units'
import { displayOf, type Display } from '~/lib/widget-config'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'
import { ALARM, More, Nothing, Part, Tile, Tiles } from './parts'

/** From which percentage on a storage pool is almost full. */
const FULL = 90

const LINK =
  'min-w-0 truncate underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-neon'

export function ProxmoxOverview(props: OverviewWidgetProps) {
  const display = displayOf('proxmox_overview', props.config)

  return (
    <ConnectorOverview {...props} kind="proxmox" system="Proxmox">
      {({ payload }, { id }) => {
        const summary = proxmoxSummary(payload)

        return (
          summary && (
            <Overview
              summary={summary}
              lists={payload}
              display={display}
              page={connectorPath('proxmox', id)}
            />
          )
        )
      }}
    </ConnectorOverview>
  )
}

interface OverviewProps {
  summary: ProxmoxSummary
  /** What else was loaded, which is only what is shown. */
  lists: Partial<Pick<ProxmoxPayload, 'nodes' | 'guests' | 'storage'>>
  display: Display<'proxmox_overview'>
  /** The address of all of it. */
  page: string
}

function Overview({ summary, lists, display, page }: OverviewProps) {
  const { density, settings } = display
  const { nodes, guests, storage } = lists
  const amount = (used: number, total: number) =>
    density === 'detailed' ? `${formatBytes(used)} of ${formatBytes(total)}` : undefined

  return (
    <>
      {settings.show_meters && (
        <div
          className={`grid items-end gap-3 ${
            density === 'detailed'
              ? 'grid-cols-[repeat(auto-fit,minmax(min(100%,13rem),1fr))]'
              : 'grid-cols-[repeat(auto-fit,minmax(min(100%,8rem),1fr))]'
          }`}
        >
          <Meter label="CPU" percent={summary.cpu_pct} />
          <Meter
            label="Memory"
            percent={summary.mem_pct}
            detail={amount(summary.mem_used_bytes, summary.mem_total_bytes)}
          />
          {density === 'detailed' && (
            <Meter
              label="Disk"
              percent={summary.disk_pct}
              detail={amount(summary.disk_used_bytes, summary.disk_total_bytes)}
            />
          )}
        </div>
      )}
      {settings.show_stats && (
        <Counts
          counts={[
            { label: 'Nodes', value: `${summary.nodes_online} / ${summary.nodes_total}` },
            { label: 'VMs', value: `${summary.vms_running} / ${summary.vms_total}` },
            { label: 'LXCs', value: `${summary.lxcs_running} / ${summary.lxcs_total}` },
          ]}
        />
      )}
      {settings.show_nodes && Array.isArray(nodes) && <Nodes nodes={nodes} page={page} />}
      {settings.show_storage && Array.isArray(storage) && <Storage storage={storage} />}
      {settings.show_guests && Array.isArray(guests) && (
        <Guests
          guests={busiestGuests(guests, settings.guest_filter)}
          title={settings.guest_filter === 'running' ? 'Running guests' : 'Guests'}
          most={settings.max_items}
          page={page}
        />
      )}
    </>
  )
}

function Nodes({ nodes, page }: { nodes: ProxmoxNode[]; page: string }) {
  return (
    <Part title="Nodes">
      <Tiles>
        {nodes.map((node) => (
          <Tile key={node.name}>
            <div className="flex items-center justify-between gap-2">
              <Link to={`${page}&node=${encodeURIComponent(node.name)}`} className={LINK}>
                {node.name}
              </Link>
              {node.status !== 'online' && (
                <span className={`lein-chip shrink-0 ${ALARM}`}>
                  {node.status === 'offline' ? 'Offline' : 'Unknown'}
                </span>
              )}
            </div>
            {node.status === 'online' && (
              <>
                <Meter label="CPU" name={`CPU of ${node.name}`} percent={node.cpu_pct} />
                <Meter
                  label="Memory"
                  name={`Memory of ${node.name}`}
                  percent={share(node.mem_used, node.mem_total)}
                />
                <p className="text-xs text-muted-foreground tabular-nums">
                  {/* The node says nothing about itself to a token without Sys.Audit. */}
                  {node.pve_version && `Load ${formatLoad(node.load1)} · `}
                  up {formatDuration(node.uptime_sec)}
                </p>
              </>
            )}
          </Tile>
        ))}
      </Tiles>
    </Part>
  )
}

function Storage({ storage }: { storage: ProxmoxStorage[] }) {
  const pools = distinctPools(storage)

  return (
    <Part title="Storage">
      {pools.length === 0 && <Nothing>There is no storage, or the token may not see it.</Nothing>}
      <Tiles>
        {pools.map((pool) => {
          const name = pool.shared ? pool.storage : `${pool.storage} on ${pool.node}`
          const used = share(pool.used_bytes, pool.total_bytes)

          return (
            <Tile key={`${pool.node} ${pool.storage}`}>
              {pool.status === 'available' ? (
                <Meter
                  label={name}
                  percent={used}
                  detail={`${formatBytes(pool.used_bytes)} of ${formatBytes(pool.total_bytes)}`}
                  alarm={used >= FULL}
                />
              ) : (
                <p className="break-words">
                  {name} <span className="text-destructive">not available</span>
                </p>
              )}
            </Tile>
          )
        })}
      </Tiles>
    </Part>
  )
}

interface GuestsProps {
  guests: ProxmoxGuest[]
  title: string
  most: number
  page: string
}

function Guests({ guests, title, most, page }: GuestsProps) {
  const shown = guests.slice(0, most)

  return (
    <Part title={title}>
      {shown.length === 0 ? (
        <Nothing>There are none, or the token may not see them.</Nothing>
      ) : (
        <Tiles size="wide">
          {shown.map((guest) => (
            <Tile key={guestKey(guest)}>
              <Guest guest={guest} page={page} />
            </Tile>
          ))}
        </Tiles>
      )}
      <More shown={shown.length} total={guests.length} to={page} />
    </Part>
  )
}

function Guest({ guest, page }: { guest: ProxmoxGuest; page: string }) {
  const running = guest.status === 'running'

  return (
    <>
      <div className="flex items-center justify-between gap-2">
        <Link
          to={`${page}&guest=${encodeURIComponent(guestKey(guest))}`}
          className={LINK}
          title={`${TYPE_LABELS[guest.type]} ${guest.vmid} on ${guest.node}`}
        >
          {guest.name}
        </Link>
        <span className={`lein-chip shrink-0 ${running ? 'lein-chip-strong lein-chip-live' : ''}`}>
          {guest.status.charAt(0).toUpperCase() + guest.status.slice(1)}
        </span>
      </div>
      <div className="flex flex-wrap items-baseline justify-between gap-x-3">
        <span className="text-xs text-muted-foreground">
          {TYPE_LABELS[guest.type]} {guest.vmid}
          {running && (
            <>
              {' '}
              · CPU{' '}
              <span className="text-foreground tabular-nums">{formatPercent(guest.cpu_pct)}</span>
            </>
          )}
        </span>
        {running && <GuestMemory guest={guest} />}
      </div>
    </>
  )
}
