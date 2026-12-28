import { useEffect } from 'react'
import { data } from 'react-router'

import { createBrowserClient, createServerClient, fetchHealth } from '~/api/client'
import { HealthWidget } from '~/components/health-widget'
import { useRefreshable } from '~/lib/use-refreshable'

import type { Route } from './+types/embed.health'

const REFRESH_MS = 15_000

const refetchHealth = async () => ({ health: await fetchHealth(createBrowserClient()) })

export const meta: Route.MetaFunction = () => [
  { title: 'Health · The Ark' },
  { name: 'robots', content: 'noindex' },
]

export const headers: Route.HeadersFunction = () => ({ 'Cache-Control': 'no-store' })

export async function loader({ request }: Route.LoaderArgs) {
  return data(
    { health: await fetchHealth(createServerClient(request)) },
    { headers: { 'Cache-Control': 'no-store' } },
  )
}

/**
 * A widget for an <iframe> on another page, without the dashboard around it. The root
 * route applies ?theme, ?palette, ?accent and ?bg to the document.
 */
export default function EmbedHealth({ loaderData }: Route.ComponentProps) {
  const { value, refresh } = useRefreshable(loaderData, refetchHealth)

  useEffect(() => {
    const timer = setInterval(() => {
      if (document.visibilityState === 'visible') {
        void refresh()
      }
    }, REFRESH_MS)

    return () => clearInterval(timer)
  }, [refresh])

  return (
    <main className="p-2">
      <HealthWidget health={value.health} />
    </main>
  )
}
