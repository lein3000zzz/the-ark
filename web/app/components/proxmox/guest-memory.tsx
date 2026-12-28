import { hostMemory, isMemoryGuessed, type ProxmoxGuest } from '~/lib/proxmox'
import { formatBytes } from '~/lib/units'

const OUTSIDE =
  'Seen from the node: nothing inside of the guest says how much is in use, for which it needs a ballooning device and its driver.'

/** The memory of a guest that runs, and what that is on its node if it is something else. */
export function GuestMemory({ guest }: { guest: ProxmoxGuest }) {
  const host = hostMemory(guest)

  return (
    <span className="text-xs text-muted-foreground tabular-nums">
      <span className="whitespace-nowrap">
        {formatBytes(guest.mem_used)} of {formatBytes(guest.mem_total)}
      </span>
      {host !== null && (
        <span
          className="whitespace-nowrap opacity-80"
          title="What it takes up on its node, along with what the guest has freed and not given back"
        >
          {' '}
          · host {formatBytes(host)}
        </span>
      )}
      {isMemoryGuessed(guest) && (
        <span className="whitespace-nowrap opacity-80" title={OUTSIDE}>
          {' '}
          · host view<span className="sr-only">. {OUTSIDE}</span>
        </span>
      )}
    </span>
  )
}
