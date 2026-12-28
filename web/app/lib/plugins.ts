import { attempt } from '~/api/attempt'
import type { ApiClient, PluginList, PluginManifest } from '~/api/client'

import { SECTIONS, type Section } from './sections'

/** The plugins that have a page of their own in this app, at the path that is their ID. */
export const OWN_PAGES = ['proxmox', 'tailscale', 'grafana', 'cliproxy']

export const hasOwnPage = (id: string): boolean => OWN_PAGES.includes(id)

/** Where the page of a plugin is. Any plugin has one, also one that nobody here has heard of. */
export const pagePath = (id: string): string =>
  hasOwnPage(id) ? `/${id}` : `/plugins/${encodeURIComponent(id)}`

/** What there is, or null when it could not be loaded. */
export async function fetchPlugins(client: ApiClient): Promise<PluginList | null> {
  const outcome = await attempt(client.GET('/api/v1/plugins'))

  return outcome.ok ? outcome.data : null
}

export const findPlugin = (plugins: PluginManifest[], id: string): PluginManifest | undefined =>
  plugins.find((plugin) => plugin.id === id)

export const ownerOfWidget = (
  plugins: PluginManifest[],
  kind: string,
): PluginManifest | undefined =>
  plugins.find(({ widget_specs }) => widget_specs.some((spec) => spec.kind === kind))

export const ownerOfEmbed = (plugins: PluginManifest[], kind: string): PluginManifest | undefined =>
  plugins.find(({ embed_specs }) => embed_specs.some((spec) => spec.kind === kind))

export interface NavEntry extends Section {
  path: string
  /** The name of an icon. */
  icon: string
}

const OWN_ICONS: Record<string, string> = {
  proxmox: 'server',
  tailscale: 'network',
  grafana: 'chart-line',
  cliproxy: 'terminal',
  embeds: 'app-window',
}

/**
 * What the navigation leads to, apart from the overview and the settings. While nobody knows which
 * plugins there are, it is what this app has a page of its own for.
 */
export function navEntries(list: PluginList | null): NavEntry[] {
  const own = SECTIONS.map((section) => ({
    ...section,
    path: `/${section.slug}`,
    icon: OWN_ICONS[section.slug] ?? '',
  }))

  if (!list) {
    return own
  }

  const plugins = list.plugins
    .flatMap(({ id, description, nav_item }) => (nav_item ? [{ id, description, nav_item }] : []))
    .toSorted((a, b) => a.nav_item.order - b.nav_item.order)
    .map(({ id, description, nav_item }) => ({
      slug: id,
      title: nav_item.label,
      summary: own.find(({ slug }) => slug === id)?.summary ?? description,
      path: pagePath(id),
      icon: nav_item.icon,
    }))

  return [...plugins, ...own.filter(({ slug }) => !hasOwnPage(slug))]
}
