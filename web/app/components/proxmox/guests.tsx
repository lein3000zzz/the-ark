import { Play, Power, RotateCcw, Square, type LucideIcon } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'

import { Choice } from '~/components/choice'
import {
  actionsFor,
  filterGuests,
  guestKey,
  isDestructive,
  TYPE_LABELS,
  type GuestState,
  type GuestType,
  type PowerAction,
  type ProxmoxGuest,
} from '~/lib/proxmox'
import { formatBytes, formatDuration, formatPercent, share } from '~/lib/units'

const STATES: { id: GuestState; label: string }[] = [
  { id: 'all', label: 'All' },
  { id: 'running', label: 'Running' },
  { id: 'stopped', label: 'Stopped' },
]

const TYPES: { id: GuestType; label: string }[] = [
  { id: 'all', label: 'All types' },
  { id: 'qemu', label: 'QEMU' },
  { id: 'lxc', label: 'LXC' },
]

export const ACTIONS: Record<PowerAction, { label: string; icon: LucideIcon }> = {
  start: { label: 'Start', icon: Play },
  reboot: { label: 'Reboot', icon: RotateCcw },
  shutdown: { label: 'Shut down', icon: Power },
  stop: { label: 'Stop', icon: Square },
}

interface GuestsProps {
  guests: ProxmoxGuest[]
  /** The names of the nodes there are. */
  nodes: string[]
  /** The node that the list is limited to, or nothing. */
  node: string
  onNode: (node: string) => void
  /** The key of the guest that a link led to. It is shown whatever the filters say. */
  focused: string | null
  /** Forgets that guest, once someone looks for something else. */
  onFilter: () => void
  /** Why nothing can be started or stopped, or null if it can. */
  readOnly: string | null
  onPower: (guest: ProxmoxGuest, action: PowerAction) => void
}

export function Guests({
  guests,
  nodes,
  node,
  onNode,
  focused,
  onFilter,
  readOnly,
  onPower,
}: GuestsProps) {
  const [query, setQuery] = useState('')
  const [state, setState] = useState<GuestState>('all')
  const [type, setType] = useState<GuestType>('all')
  const row = useRef<HTMLTableRowElement>(null)
  const fitting = new Set(filterGuests(guests, { query, state, type, node }))
  const shown = guests.filter((guest) => fitting.has(guest) || guestKey(guest) === focused)

  // Once for each link, and not with every new measurement.
  useEffect(() => {
    if (focused) {
      row.current?.scrollIntoView({ block: 'center' })
    }
  }, [focused])

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="guests-title"
    >
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h2 id="guests-title" className="font-medium">
          Virtual machines and containers
        </h2>
        {readOnly && (
          <span className="lein-chip" title={readOnly}>
            Read-only<span className="sr-only">: {readOnly}</span>
          </span>
        )}
      </header>
      <div className="flex flex-wrap items-center gap-3">
        <input
          type="search"
          className="lein-field w-full sm:w-56"
          aria-label="Search guests"
          placeholder="Name, ID or tag"
          value={query}
          onChange={({ target }) => {
            setQuery(target.value)
            onFilter()
          }}
        />
        <Choice
          label="State"
          options={STATES}
          selected={state}
          onSelect={(id) => {
            setState(id)
            onFilter()
          }}
        />
        <Choice
          label="Type"
          options={TYPES}
          selected={type}
          onSelect={(id) => {
            setType(id)
            onFilter()
          }}
        />
        {(nodes.length > 1 || node) && (
          <select
            className="lein-field w-auto"
            aria-label="Node"
            value={node}
            onChange={({ target }) => onNode(target.value)}
          >
            <option value="">All nodes</option>
            {/* A link may name one that is gone. */}
            {(node && !nodes.includes(node) ? [...nodes, node] : nodes).map((name) => (
              <option key={name} value={name}>
                {name}
              </option>
            ))}
          </select>
        )}
        <output className="ml-auto text-xs text-muted-foreground">
          {shown.length} of {guests.length}
        </output>
      </div>
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {guests.length === 0
            ? 'There are no guests, or the token may not see them.'
            : 'No guest fits.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Status</th>
                <th scope="col">ID</th>
                <th scope="col">Name</th>
                <th scope="col">Node</th>
                <th scope="col">Type</th>
                <th scope="col" className="lein-table-number">
                  CPU
                </th>
                <th scope="col">Memory</th>
                <th scope="col" className="lein-table-number">
                  Disk
                </th>
                <th scope="col" className="lein-table-number">
                  Net in / out
                </th>
                <th scope="col" className="lein-table-number">
                  Uptime
                </th>
                {!readOnly && <th scope="col">Power</th>}
              </tr>
            </thead>
            <tbody>
              {shown.map((guest) => {
                const key = guestKey(guest)

                return (
                  <tr
                    key={key}
                    ref={key === focused ? row : undefined}
                    className={key === focused ? 'outline-2 -outline-offset-2 outline-neon' : ''}
                    aria-current={key === focused || undefined}
                  >
                    <Cells guest={guest} />
                    {!readOnly && (
                      <td>
                        <PowerButtons guest={guest} onPower={onPower} />
                      </td>
                    )}
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function Cells({ guest }: { guest: ProxmoxGuest }) {
  const running = guest.status === 'running'

  return (
    <>
      <td>
        <span className={`lein-chip ${running ? 'lein-chip-strong lein-chip-live' : ''}`}>
          {guest.template
            ? 'Template'
            : guest.status.charAt(0).toUpperCase() + guest.status.slice(1)}
        </span>
      </td>
      <td className="tabular-nums">{guest.vmid}</td>
      <th scope="row" className="min-w-40">
        <span className="break-words">{guest.name}</span>
        {guest.tags.length > 0 && (
          <span className="mt-1 flex flex-wrap gap-1">
            {guest.tags.map((tag) => (
              <span key={tag} className="lein-chip text-[0.65rem]">
                {tag}
              </span>
            ))}
          </span>
        )}
      </th>
      <td>{guest.node}</td>
      <td>{TYPE_LABELS[guest.type]}</td>
      <td className="lein-table-number whitespace-nowrap">
        {running ? formatPercent(guest.cpu_pct) : '–'}
      </td>
      <td className="min-w-36">
        {running ? (
          <span className="grid gap-1">
            <progress
              className="lein-bar"
              aria-label={`Memory of ${guest.name}`}
              max={100}
              value={Math.min(share(guest.mem_used, guest.mem_total), 100)}
            />
            <span className="text-xs whitespace-nowrap text-muted-foreground">
              {formatBytes(guest.mem_used)} of {formatBytes(guest.mem_total)}
            </span>
          </span>
        ) : (
          <span className="text-xs text-muted-foreground">{formatBytes(guest.mem_total)}</span>
        )}
      </td>
      <td className="lein-table-number whitespace-nowrap">
        {/* What is used inside of a virtual machine is not known. */}
        {guest.disk_used > 0 && `${formatBytes(guest.disk_used)} of `}
        {formatBytes(guest.disk_total)}
      </td>
      <td className="lein-table-number whitespace-nowrap">
        {running ? `${formatBytes(guest.net_in)} / ${formatBytes(guest.net_out)}` : '–'}
      </td>
      <td className="lein-table-number whitespace-nowrap">
        {running ? formatDuration(guest.uptime_sec) : '–'}
      </td>
    </>
  )
}

function PowerButtons({
  guest,
  onPower,
}: {
  guest: ProxmoxGuest
  onPower: GuestsProps['onPower']
}) {
  return (
    <span className="flex gap-1.5">
      {actionsFor(guest).map((action) => {
        const { label, icon: Icon } = ACTIONS[action]

        return (
          <button
            key={action}
            type="button"
            className={`lein-button lein-button-icon lein-button-small ${
              isDestructive(action) ? 'lein-button-danger' : ''
            }`}
            title={label}
            aria-label={`${label} ${guest.name}`}
            onClick={() => onPower(guest, action)}
          >
            <Icon size={13} aria-hidden />
          </button>
        )
      })}
    </span>
  )
}
