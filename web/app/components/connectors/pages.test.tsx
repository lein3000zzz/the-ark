import { describe, expect, it } from 'vitest'

import { Cluster } from '~/components/proxmox/cluster'
import { PROXMOX_FORM } from '~/components/proxmox/proxmox-form'
import { TAILSCALE_FORM } from '~/components/tailscale/tailscale-form'
import { Tailnet } from '~/components/tailscale/tailnet'
import { ProxmoxOverview } from '~/components/widgets/proxmox-overview'
import { TailscaleOverview } from '~/components/widgets/tailscale-overview'
import type { ConnectorPageData } from '~/lib/connector-page'
import {
  connectorOf as connector,
  renderPage as render,
  snapshotOf as snapshot,
} from '~/lib/render.fixture'

import { ConnectorPage } from './connector-page'

const guest = {
  vmid: 100,
  name: '<b>web</b>',
  node: 'pve1',
  type: 'qemu',
  status: 'running',
  cpu_pct: 25,
  cpus: 4,
  mem_used: 1024 ** 3,
  mem_total: 2 * 1024 ** 3,
  disk_used: 0,
  disk_total: 32 * 1024 ** 3,
  net_in: 2048,
  net_out: 4096,
  disk_read: 0,
  disk_write: 0,
  uptime_sec: 90000,
  tags: ['prod'],
  template: false,
}

const proxmoxSummary = {
  nodes_total: 2,
  nodes_online: 1,
  vms_total: 5,
  vms_running: 3,
  lxcs_total: 7,
  lxcs_running: 6,
  cpu_pct: 12.5,
  mem_used_bytes: 1024 ** 3,
  mem_total_bytes: 4 * 1024 ** 3,
  mem_pct: 25,
  disk_used_bytes: 0,
  disk_total_bytes: 0,
  disk_pct: 0,
}

const cluster = (allowed: boolean) =>
  snapshot({
    summary: proxmoxSummary,
    nodes: [
      {
        name: 'pve1',
        status: 'online',
        cpu_pct: 10,
        cpu_cores: 12,
        cpu_model: 'Xeon',
        load1: 1.5,
        load5: 0.75,
        load15: 0.25,
        mem_used: 1,
        mem_total: 2,
        swap_used: 0,
        swap_total: 0,
        disk_used: 1,
        disk_total: 4,
        uptime_sec: 60,
        pve_version: '8.2.4',
        kernel: '6.8.8',
      },
      { name: 'pve2', status: 'offline' },
    ],
    guests: [guest, { ...guest, vmid: 101, name: 'db', status: 'stopped', node: 'pve2' }],
    storage: [
      {
        storage: 'nas',
        node: 'pve1',
        type: 'nfs',
        status: 'available',
        used_bytes: 1,
        total_bytes: 2,
        shared: true,
        content: ['iso'],
      },
    ],
    capabilities: { allow_power_actions: allowed, can_power_manage: allowed },
  })

const clusterPage = (allowed: boolean, address?: string) =>
  render(
    <Cluster
      connector={connector({ config: { allow_power_actions: allowed } })}
      snapshot={cluster(allowed)}
    />,
    address,
  )

describe('Cluster', () => {
  it('shows the cluster, its nodes and its guests', () => {
    const html = clusterPage(false)

    expect(html).toContain('13%')
    expect(html).toContain('1 GiB of 4 GiB')
    expect(html).toContain('1.50 · 0.75 · 0.25')
    expect(html).toContain('8.2.4')
    expect(html).toContain('Offline')
    expect(html).toContain('1 storage pool')
    expect(html).toContain('&lt;b&gt;web&lt;/b&gt;')
    expect(html).toContain('2 KiB / 4 KiB')
    expect(html).toContain('1 d 1 h')
    expect(html).toContain('pve1: load')
  })

  it('offers nothing that is not allowed', () => {
    const html = clusterPage(false)

    expect(html).toContain('Read-only')
    expect(html).toContain('Power actions are turned off for this connector.')
    expect(html).not.toContain('aria-label="Stop')
    expect(html).not.toContain('aria-label="Start')
  })

  it('offers what fits the state of each guest', () => {
    const html = clusterPage(true)

    expect(html).not.toContain('Read-only')
    expect(html).toContain('aria-label="Start db"')
    expect(html).not.toContain('aria-label="Stop db"')
    expect(html).toContain('aria-label="Stop &lt;b&gt;web&lt;/b&gt;"')
  })

  it('marks the guest that a link leads to, also when a filter would hide it', () => {
    const html = clusterPage(false, '/?node=pve1&guest=pve2/qemu/101')

    expect(html).toMatch(/aria-current="true"[^]*db/)
    expect(html.match(/aria-current/g)).toHaveLength(1)
    expect(clusterPage(false, '/?node=pve1')).not.toContain('>db<')
  })

  it('says so when a snapshot cannot be read', () => {
    expect(render(<Cluster connector={connector()} snapshot={snapshot({ nodes: 1 })} />)).toContain(
      'nothing to show yet',
    )
  })
})

const guestPage = (more: object) => {
  const { payload } = cluster(false)

  return render(
    <Cluster
      connector={connector()}
      snapshot={snapshot({ ...payload, guests: [{ ...guest, ...more }] })}
    />,
  )
}

describe('the memory of a guest', () => {
  const GiB = 1024 ** 3

  it('is that of the guest, with what it is on the node beside it', () => {
    const html = guestPage({ mem_total: 8 * GiB, mem_host: 5 * GiB })

    expect(html).toContain('1 GiB of 8 GiB')
    expect(html).toContain('host 5 GiB')
    expect(html).not.toContain('host view')
  })

  it('has a note when the guest says nothing of it', () => {
    expect(guestPage({ mem_host: GiB })).toContain('host view')
    expect(guestPage({ mem_host: GiB })).toContain('ballooning device')
    expect(guestPage({ mem_host: GiB })).not.toContain('host 1 GiB')
  })

  it('needs no more words on an older Proxmox', () => {
    expect(guestPage({})).not.toMatch(/host (view|\d)/)
  })
})

const clusterWith = (config: object, more: object = {}, name = 'c1') => {
  const { payload } = cluster(false)
  const guests = [
    { ...guest, mem_total: 8 * 1024 ** 3, mem_host: 5 * 1024 ** 3 },
    ...Array.from({ length: 7 }, (_, index) => ({
      ...guest,
      vmid: 200 + index,
      name: `idle-${index}`,
      cpu_pct: 0,
    })),
    { ...guest, vmid: 300, name: 'off', status: 'stopped' },
  ]

  return render(
    <ProxmoxOverview
      connectors={[connector(), connector({ id: 'c2', name: 'Office' })]}
      summaries={{ [name]: snapshot({ ...payload, guests, ...more }) }}
      config={{ ...config }}
    />,
  )
}

describe('the Proxmox widget', () => {
  it('is about numbers alone when it is compact', () => {
    const html = clusterWith({ density: 'compact' })

    expect(html).toContain('3 / 5')
    expect(html).not.toMatch(/lein-bar|idle-0|nas/)
  })

  it('has nothing more than before without a config', () => {
    const html = clusterWith({})

    expect(html.match(/<progress/g)).toHaveLength(2)
    expect(html).not.toMatch(/idle-0|nas|pve1|<h3/)
    expect(html).not.toContain('Disk')
  })

  it('has nodes, storage and the busiest guests when it is detailed', () => {
    const html = clusterWith({ density: 'detailed', max_items: 5 })

    expect(html).toContain('Disk')
    expect(html).toContain('Load 1.50 · ')
    expect(html).toContain('aria-label="CPU of pve1"')
    expect(html).toContain('Offline')
    expect(html).toContain('nas')
    expect(html).toContain('&lt;b&gt;web&lt;/b&gt;')
    expect(html).toContain('host 5 GiB')
    expect(html).toContain('href="/proxmox?connector=c1&amp;guest=pve1%2Fqemu%2F100"')
    expect(html).toContain('idle-3')
    expect(html).not.toMatch(/idle-4|>off</)
    expect(html).toContain('>3 more</a>')
    expect(clusterWith({ density: 'detailed', guest_filter: 'all' })).toContain('>off</a>')
  })

  it('shows one thing without the others', () => {
    const html = clusterWith({ show_meters: false, show_stats: false, show_storage: true })

    expect(html.match(/<progress/g)).toHaveLength(1)
    expect(html).toContain('nas')
    expect(html).not.toContain('3 / 5')
  })

  it('is about one connector if that is chosen', () => {
    expect(clusterWith({})).toContain('Office')
    expect(clusterWith({ connector_id: 'c1' })).toContain('3 / 5')
    expect(clusterWith({ connector_id: 'c1' })).not.toContain('Office')
    expect(clusterWith({ connector_id: 'c2' })).not.toContain('3 / 5')
    expect(clusterWith({ connector_id: 'gone' })).toContain('is gone')
  })

  it('does without what has not been loaded', () => {
    const html = clusterWith({ density: 'detailed' }, { guests: undefined, nodes: 1 })

    expect(html).toContain('3 / 5')
    expect(html).not.toContain('Running guests')
  })
})

const tailscaleSummary = {
  devices_total: 4,
  devices_online: 3,
  devices_offline: 1,
  exit_nodes_total: 2,
  exit_nodes_online: 1,
  keys_expired: 1,
  keys_expiring_soon: 0,
  unauthorized_count: 0,
  updates_available: 1,
}

const device = {
  id: 'd1',
  name: 'nas.tail1.ts.net',
  hostname: 'nas',
  user: 'ada@example.com',
  os: 'linux',
  client_version: '1.80.0-t1',
  update_available: true,
  addresses: ['100.64.0.2'],
  online: false,
  last_seen: '2026-01-02T03:04:05Z',
  tags: ['tag:server'],
  authorized: false,
  is_exit_node: true,
  exit_node_enabled: false,
  key_expiry_disabled: false,
  expires: '2026-01-01T00:00:00Z',
  key_expired: true,
  key_expiring_soon: false,
}

const tailnetPage = (summary: object) =>
  render(
    <Tailnet
      connector={connector({ kind: 'tailscale' })}
      snapshot={snapshot({ summary, devices: [device], expiry_warn_days: 14 })}
    />,
  )

describe('Tailnet', () => {
  it('shows the devices and what is wrong with them', () => {
    const html = tailnetPage(tailscaleSummary)

    expect(html).toContain('role="alert"')
    expect(html).toContain('1 key has expired.')
    expect(html).toContain('nas.tail1.ts.net')
    expect(html).toContain('aria-label="Copy 100.64.0.2"')
    expect(html).toContain('Update available')
    expect(html).toContain('Not approved')
    expect(html).toContain('Offered, not approved')
    expect(html).toContain('Expired 2026-01-01')
    expect(html).toContain('2026-01-02 03:04 UTC')
  })

  it('does not warn of nothing', () => {
    expect(tailnetPage({ ...tailscaleSummary, keys_expired: 0 })).not.toContain('role="alert"')
  })
})

describe('the Tailscale widget', () => {
  const online = {
    ...device,
    id: 'd2',
    hostname: 'router',
    addresses: ['100.64.0.3', 'fd7a::3'],
    online: true,
    authorized: true,
    exit_node_enabled: true,
    key_expired: false,
  }
  const tailnetWith = (config: object) =>
    render(
      <TailscaleOverview
        connectors={[connector({ kind: 'tailscale' })]}
        summaries={{ c1: snapshot({ summary: tailscaleSummary, devices: [device, online] }) }}
        config={{ ...config }}
      />,
    )

  it('has as much on it as it is told to', () => {
    const compact = tailnetWith({ density: 'compact' })

    expect(compact).toContain('3 / 4')
    expect(compact).not.toMatch(/lein-bar|router/)

    expect(tailnetWith({})).toContain('75% online')
    expect(tailnetWith({})).not.toContain('Key warnings')
    expect(compact).toMatch(/Key warnings<\/dt>.*text-destructive">1</)
    expect(tailnetWith({})).not.toContain('router')
  })

  it('lists devices with what there is to know at a glance', () => {
    const html = tailnetWith({ density: 'detailed' })

    expect(html).toContain('router')
    expect(html).toContain('aria-label="Copy 100.64.0.3"')
    expect(html).not.toContain('fd7a')
    expect(html).toContain('Exit node<')
    expect(html).not.toContain('>nas<')
  })

  it('lists those with an issue, or all of them', () => {
    const issues = tailnetWith({ show_devices: true, device_filter: 'issues' })

    expect(issues).toContain('>nas<')
    expect(issues).toContain('Expired 2026-01-01')
    expect(issues).toContain('Not approved')
    expect(issues).not.toContain('>router<')
    expect(tailnetWith({ show_devices: true, device_filter: 'all' })).toMatch(/>router<[^]*>nas</)
  })
})

const connectorPage = (loaded: ConnectorPageData) =>
  render(
    <ConnectorPage
      loaded={loaded}
      title="Proxmox"
      summary="Nodes"
      form={PROXMOX_FORM}
      intro="How to connect"
    >
      {() => 'What it said'}
    </ConnectorPage>,
  )

describe('ConnectorPage', () => {
  it('explains how to connect the first one', () => {
    const html = connectorPage({ connectors: [], selected: null, shown: null })

    expect(html).toContain('How to connect')
    expect(html).toContain('Add cluster')
  })

  it('lets one of several be chosen', () => {
    const connectors = [connector(), connector({ id: 'c2', name: 'Office' })]
    const html = connectorPage({ connectors, selected: 'c2', shown: snapshot({}) })

    expect(html).toMatch(/aria-pressed="false"[^>]*>Home</)
    expect(html).toMatch(/aria-pressed="true"[^>]*>Office</)
    expect(html).toContain('What it said')
    expect(html).toContain('aria-label="Alert me about Office"')
    expect(html).toContain(
      'href="/alerts?tab=rules&amp;new=1&amp;source_kind=connector&amp;source_id=c2&amp;connector_kind=proxmox"',
    )
  })

  it('keeps showing what there was, and says that it is old', () => {
    const down = connector({ last_status: 'error', last_error: 'no answer in time' })

    expect(connectorPage({ connectors: [down], selected: 'c1', shown: null })).not.toContain(
      'What it said',
    )

    const html = connectorPage({ connectors: [down], selected: 'c1', shown: snapshot({}) })

    expect(html).toContain('no answer in time')
    expect(html).toContain('What follows is from 2026-01-02 03:04 UTC.')
    expect(html).toContain('What it said')
  })

  it('does not take a failure for a connector that was never read', () => {
    const html = connectorPage({
      connectors: [connector()],
      selected: 'c1',
      shown: null,
      failed: true,
    })

    expect(html).toContain('What it said could not be loaded')
    expect(html).not.toContain('Waiting for the first answer')
  })

  it('says when the connectors could not be loaded', () => {
    expect(connectorPage({ connectors: null, selected: null, shown: null })).toContain(
      'could not be loaded',
    )
  })
})

const formOf = (fields: Record<string, string>) => {
  const data = new FormData()

  for (const [name, value] of Object.entries(fields)) {
    data.set(name, value)
  }

  return data
}

describe('the forms', () => {
  it('read what Proxmox needs', () => {
    expect(
      PROXMOX_FORM.read(
        formOf({
          base_url: ' https://pve:8006 ',
          token_id: 'a@pve!b ',
          token_secret: '',
          allow_power_actions: 'on',
        }),
      ),
    ).toEqual({
      config: { base_url: 'https://pve:8006', tls_skip_verify: false, allow_power_actions: true },
      secret: { token_id: 'a@pve!b', token_secret: '' },
    })
  })

  it('send only the credentials of the chosen kind', () => {
    const fields = { tailnet: '-', expiry_warn_days: '7', base_url: '' }

    expect(
      TAILSCALE_FORM.read(
        formOf({ ...fields, auth_mode: 'api_key', api_key: 'k', client_id: 'x' }),
      ),
    ).toEqual({
      config: { tailnet: '-', auth_mode: 'api_key', expiry_warn_days: 7 },
      secret: { api_key: 'k' },
    })
    expect(
      TAILSCALE_FORM.read(
        formOf({ ...fields, auth_mode: 'oauth', client_id: 'i', client_secret: 's' }),
      ).secret,
    ).toEqual({ client_id: 'i', client_secret: 's' })
  })

  it('never have a saved credential in them, and do not ask for it again', () => {
    const html = render(PROXMOX_FORM.fields(connector({ config: { base_url: 'https://pve' } })))

    expect(html).toContain('value="https://pve"')
    expect(html).toMatch(/name="token_secret"(?![^>]*required)/)
    expect(render(PROXMOX_FORM.fields(null))).toMatch(/<input[^>]*name="token_secret"[^>]*>/)
  })
})

describe('the widgets', () => {
  it('sum up each connector, with a link to it', () => {
    const html = render(
      <ProxmoxOverview
        connectors={[connector(), connector({ id: 't', kind: 'tailscale', name: 'Net' })]}
        summaries={{ c1: snapshot({ summary: proxmoxSummary }) }}
      />,
    )

    expect(html).toContain('href="/proxmox?connector=c1"')
    expect(html).toContain('3 / 5')
    expect(html).toContain('6 / 7')
    expect(html).toContain('lein-bar')
    expect(html).not.toContain('Net')
  })

  it('show what is wrong with a tailnet', () => {
    const html = render(
      <TailscaleOverview
        connectors={[
          connector({ kind: 'tailscale', last_status: 'degraded', last_error: '1 key expired' }),
        ]}
        summaries={{ c1: snapshot({ summary: tailscaleSummary }) }}
      />,
    )

    expect(html).toContain('href="/tailscale?connector=c1"')
    expect(html).toContain('3 / 4')
    expect(html).toContain('1 key expired')
  })

  it('lead to the page while there is nothing', () => {
    expect(render(<ProxmoxOverview connectors={[]} summaries={{}} />)).toContain('href="/proxmox"')
    expect(render(<TailscaleOverview connectors={null} summaries={null} />)).toContain(
      'could not be loaded',
    )
  })

  it('show no old numbers after a poll that failed', () => {
    const html = render(
      <ProxmoxOverview
        connectors={[connector({ last_status: 'error', last_error: 'refused' })]}
        summaries={{ c1: snapshot({}) }}
      />,
    )

    expect(html).toContain('refused')
    expect(html).not.toContain('Nodes')
  })
})
