import { useMemo, type ReactNode } from 'react'

import { createBrowserClient, type PluginList } from '~/api/client'
import { fetchPlugins } from '~/lib/plugins'
import { PluginsContext } from '~/lib/plugins-context'
import { useLive, type LiveSource } from '~/lib/use-live'

interface PluginsProviderProps {
  /** The plugins as the layout has loaded them. */
  loaded: PluginList | null
  children: ReactNode
}

/** Says which plugins there are, also when that changes while the page is open. */
export function PluginsProvider({ loaded, children }: PluginsProviderProps) {
  const source = useMemo<LiveSource<PluginList | null, 'plugins'>>(
    () => ({
      stale: ({ name }) => (name === 'plugins.changed' || name === 'resync' ? ['plugins'] : []),
      apply: (list) => list,
      async load() {
        const fresh = await fetchPlugins(createBrowserClient())

        return (list) => fresh ?? list
      },
    }),
    [],
  )
  const { data } = useLive(loaded, source)

  return <PluginsContext value={data}>{children}</PluginsContext>
}
