import { useEffect, useRef, useState } from 'react'

import { Choice } from '~/components/choice'
import { CopyButton } from '~/components/copy-button'
import { formatDateTime } from '~/lib/health'
import {
  DEVICE_FILTERS,
  filterDevices,
  type DeviceFilter,
  type TailscaleDevice,
} from '~/lib/tailscale'

interface DevicesProps {
  devices: TailscaleDevice[]
  /** The ID of the device that a link led to. It is shown whatever the filters say. */
  focused: string | null
  /** Forgets that device, once someone looks for something else. */
  onFilter: () => void
}

export function Devices({ devices, focused, onFilter }: DevicesProps) {
  const [query, setQuery] = useState('')
  const [filter, setFilter] = useState<DeviceFilter>('all')
  const row = useRef<HTMLTableRowElement>(null)
  const fitting = new Set(filterDevices(devices, filter, query))
  const shown = devices.filter((device) => fitting.has(device) || device.id === focused)

  // Once for each link, and not with every new measurement.
  useEffect(() => {
    if (focused) {
      row.current?.scrollIntoView({ block: 'center' })
    }
  }, [focused])

  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="devices-title"
    >
      <h2 id="devices-title" className="font-medium">
        Devices
      </h2>
      <div className="flex flex-wrap items-center gap-3">
        <input
          type="search"
          className="lein-field w-full sm:w-56"
          aria-label="Search devices"
          placeholder="Name, address or tag"
          value={query}
          onChange={({ target }) => {
            setQuery(target.value)
            onFilter()
          }}
        />
        <Choice
          label="Which devices"
          options={DEVICE_FILTERS}
          selected={filter}
          onSelect={(id) => {
            setFilter(id)
            onFilter()
          }}
        />
        <output className="ml-auto text-xs text-muted-foreground">
          {shown.length} of {devices.length}
        </output>
      </div>
      {shown.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          {devices.length === 0 ? 'There are no devices on this tailnet.' : 'No device fits.'}
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Status</th>
                <th scope="col">Name</th>
                <th scope="col">Addresses</th>
                <th scope="col">System</th>
                <th scope="col">Tags</th>
                <th scope="col">Exit node</th>
                <th scope="col">Key</th>
                <th scope="col">Last seen</th>
              </tr>
            </thead>
            <tbody>
              {shown.map((device) => (
                <tr
                  key={device.id}
                  ref={device.id === focused ? row : undefined}
                  className={
                    device.id === focused ? 'outline-2 -outline-offset-2 outline-neon' : ''
                  }
                  aria-current={device.id === focused || undefined}
                >
                  <Cells device={device} />
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

const ALARM = 'border-destructive text-destructive'

function Cells({ device }: { device: TailscaleDevice }) {
  return (
    <>
      <td>
        <span className="flex flex-col items-start gap-1">
          <span className={`lein-chip ${device.online ? 'lein-chip-strong lein-chip-live' : ''}`}>
            {device.online ? 'Online' : 'Offline'}
          </span>
          {!device.authorized && <span className={`lein-chip ${ALARM}`}>Not approved</span>}
        </span>
      </td>
      <th scope="row" className="min-w-48">
        {device.hostname}
        <span className="block text-xs break-all text-muted-foreground">{device.name}</span>
        {device.user && (
          <span className="block text-xs break-all text-muted-foreground">{device.user}</span>
        )}
      </th>
      <td className="whitespace-nowrap">
        <span className="grid justify-items-start gap-1">
          {device.addresses.map((address) => (
            <CopyButton key={address} text={address} />
          ))}
        </span>
      </td>
      <td className="whitespace-nowrap">
        {device.os || '–'}
        {/* What follows the dash is the commit it was built from. */}
        <span className="block text-xs text-muted-foreground" title={device.client_version}>
          {device.client_version.split('-')[0]}
        </span>
        {device.update_available && <span className="lein-chip mt-1">Update available</span>}
      </td>
      <td>
        <span className="flex flex-wrap gap-1">
          {device.tags.length === 0 && '–'}
          {device.tags.map((tag) => (
            <span key={tag} className="lein-chip">
              {tag.replace(/^tag:/, '')}
            </span>
          ))}
        </span>
      </td>
      <td>
        {device.is_exit_node ? (
          <span className={`lein-chip ${device.exit_node_enabled ? 'lein-chip-strong' : ''}`}>
            {device.exit_node_enabled ? 'Exit node' : 'Offered, not approved'}
          </span>
        ) : (
          '–'
        )}
      </td>
      <td className="whitespace-nowrap">
        <KeyState device={device} />
      </td>
      <td className="whitespace-nowrap text-muted-foreground">
        {device.online ? 'Now' : device.last_seen ? formatDateTime(device.last_seen) : 'Unknown'}
      </td>
    </>
  )
}

/** Until when the key of a device is good. */
export function KeyState({ device }: { device: TailscaleDevice }) {
  if (device.key_expiry_disabled || !device.expires) {
    return <span className="text-muted-foreground">Does not expire</span>
  }

  const date = formatDateTime(device.expires).slice(0, 10)

  if (device.key_expired) {
    return <span className={`lein-chip ${ALARM}`}>Expired {date}</span>
  }

  return device.key_expiring_soon ? (
    <span className={`lein-chip border-dashed ${ALARM}`}>Expires {date}</span>
  ) : (
    date
  )
}
