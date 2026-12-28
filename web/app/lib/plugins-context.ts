import { createContext, useContext } from 'react'

import type { PluginList, PluginManifest } from '~/api/client'

/** The plugins that the layout has loaded, or null when it could not. */
export const PluginsContext = createContext<PluginList | null>(null)

export const usePluginList = (): PluginList | null => useContext(PluginsContext)

const NONE: PluginManifest[] = []

/** The plugins there are. There are none while nobody knows. */
export const usePlugins = (): PluginManifest[] => usePluginList()?.plugins ?? NONE
