export interface Section {
  slug: string
  title: string
  summary: string
}

/** The parts of the dashboard, in the order of the navigation. */
export const SECTIONS: Section[] = [
  {
    slug: 'proxmox',
    title: 'Proxmox',
    summary: 'Nodes, virtual machines and containers, with live usage.',
  },
  {
    slug: 'tailscale',
    title: 'Tailscale',
    summary: 'The devices on the tailnet, exit nodes, and keys that expire.',
  },
  {
    slug: 'grafana',
    title: 'Grafana',
    summary: 'Alerts, dashboards, and numbers from the data sources of Grafana.',
  },
  {
    slug: 'cliproxy',
    title: 'CLIProxy',
    summary: 'Accounts, what is left of their quotas, and the requests of the proxy.',
  },
  {
    slug: 'embeds',
    title: 'Embeds',
    summary: 'Widgets and badges to put on other pages.',
  },
]
