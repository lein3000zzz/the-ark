import { CopyButton } from '~/components/copy-button'
import { Meter } from '~/components/meter'
import { KeyState } from '~/components/tailscale/devices'
import { connectorPath } from '~/lib/connector-page'
import {
  keyWarnings,
  listedDevices,
  tailscaleSummary,
  type TailscaleDevice,
  type TailscaleSummary,
} from '~/lib/tailscale'
import { share } from '~/lib/units'
import { displayOf, type Display, type DisplaySettings } from '~/lib/widget-config'

import { ConnectorOverview, Counts, type OverviewWidgetProps } from './connector-overview'
import { ALARM, More, Nothing, Part, Tile, Tiles } from './parts'

export function TailscaleOverview(props: OverviewWidgetProps) {
  const display = displayOf('tailscale_overview', props.config)

  return (
    <ConnectorOverview {...props} kind="tailscale" system="Tailscale">
      {({ payload }, { id }) => {
        const summary = tailscaleSummary(payload)
        const { settings } = display

        return (
          summary && (
            <>
              {settings.show_meter && (
                <Meter
                  label="Devices"
                  percent={share(summary.devices_online, summary.devices_total)}
                  of="online"
                />
              )}
              {settings.show_stats && <Stats summary={summary} display={display} />}
              {settings.show_devices && Array.isArray(payload.devices) && (
                <Devices
                  devices={payload.devices as TailscaleDevice[]}
                  which={settings.device_filter}
                  most={settings.max_items}
                  page={connectorPath('tailscale', id)}
                />
              )}
            </>
          )
        )
      }}
    </ConnectorOverview>
  )
}

interface StatsProps {
  summary: TailscaleSummary
  display: Display<'tailscale_overview'>
}

function Stats({ summary, display: { density } }: StatsProps) {
  const keys = keyWarnings(summary)

  return (
    <Counts
      counts={[
        { label: 'Online', value: `${summary.devices_online} / ${summary.devices_total}` },
        {
          label: 'Exit nodes',
          value: `${summary.exit_nodes_online} / ${summary.exit_nodes_total}`,
        },
        // Otherwise it is only in the connector's own message, over the numbers.
        ...(density !== 'standard'
          ? [
              {
                label: 'Key warnings',
                value: <span className={keys > 0 ? 'text-destructive' : ''}>{keys}</span>,
              },
            ]
          : []),
        { label: 'Updates', value: summary.updates_available },
      ]}
    />
  )
}

type Which = DisplaySettings['tailscale_overview']['device_filter']

const NONE: Record<Which, string> = {
  online: 'No device is online.',
  issues: 'No device needs anyone: every key is good, and every device is approved.',
  all: 'There are no devices on this tailnet.',
}

const TITLES: Record<Which, string> = {
  online: 'Devices online',
  issues: 'Devices with issues',
  all: 'Devices',
}

interface DevicesProps {
  devices: TailscaleDevice[]
  which: Which
  most: number
  page: string
}

function Devices({ devices, which, most, page }: DevicesProps) {
  const fitting = listedDevices(devices, which)
  const shown = fitting.slice(0, most)

  return (
    <Part title={TITLES[which]}>
      {shown.length === 0 ? (
        <Nothing>{NONE[which]}</Nothing>
      ) : (
        <Tiles size="wide">
          {shown.map((device) => (
            <Tile key={device.id}>
              <Device device={device} />
            </Tile>
          ))}
        </Tiles>
      )}
      <More shown={shown.length} total={fitting.length} to={page} />
    </Part>
  )
}

function Device({ device }: { device: TailscaleDevice }) {
  const { online, hostname, name, os, addresses } = device
  const { authorized, is_exit_node, exit_node_enabled, key_expired, key_expiring_soon } = device
  const [address] = addresses

  return (
    <>
      <div className="flex items-center justify-between gap-3">
        <span className="flex min-w-0 items-center gap-2">
          <span
            className={`size-1.5 shrink-0 rounded-full ${online ? 'bg-neon' : 'bg-muted-foreground'}`}
            aria-hidden
          />
          <span className="truncate" title={name}>
            {hostname}
          </span>
          <span className="sr-only">{online ? 'online' : 'offline'}</span>
        </span>
        <span className="shrink-0 text-xs text-muted-foreground">{os}</span>
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-xs">
        {address && <CopyButton text={address} />}
        {is_exit_node && exit_node_enabled && (
          <span className="lein-chip lein-chip-strong">Exit node</span>
        )}
        {!authorized && <span className={`lein-chip ${ALARM}`}>Not approved</span>}
        {(key_expired || key_expiring_soon) && <KeyState device={device} />}
      </div>
    </>
  )
}
