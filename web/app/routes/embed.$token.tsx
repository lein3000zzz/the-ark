import { useEffect, useState } from 'react'
import { data } from 'react-router'

import { attempt } from '~/api/attempt'
import {
  createBrowserClient,
  createServerClient,
  type ApiClient,
  type EmbedView,
} from '~/api/client'
import { EmbedCard, EmbedMissing } from '~/components/embeds/embed-card'
import { embedHeaders } from '~/lib/embed'
import { mayStreamHere, watchEmbed, type EmbedAnswer } from '~/lib/watch-embed'

import type { Route } from './+types/embed.$token'

const RELOAD_MS = 30_000

export const meta: Route.MetaFunction = ({ loaderData }) => [
  { title: `${loaderData?.view?.title ?? 'Embed'} · The Ark` },
  { name: 'robots', content: 'noindex' },
]

export const headers: Route.HeadersFunction = ({ loaderHeaders }) => loaderHeaders

async function askFor(client: ApiClient, token: string): Promise<EmbedAnswer> {
  const outcome = await attempt(
    client.GET('/api/v1/public/embeds/{token}', { params: { path: { token } } }),
  )

  if (outcome.ok) {
    return { view: outcome.data }
  }

  return outcome.status === 404 ? 'gone' : 'unavailable'
}

/**
 * A widget for an <iframe> on another page. Nobody signs in to it: whoever has the token sees it,
 * and the API only says what strangers may know.
 */
export async function loader({ request, params }: Route.LoaderArgs) {
  const answer = await askFor(createServerClient(request), params.token)

  // Any site may frame a page that has nothing on it. When there is something to show, the page is
  // asked for again, and then comes with the policy that belongs to it.
  if (answer === 'gone' || answer === 'unavailable') {
    const gone = answer === 'gone'

    return data({ view: null, gone }, { status: gone ? 404 : 503, headers: embedHeaders([]) })
  }

  const { view } = answer

  return data({ view, gone: false }, { headers: embedHeaders(view.allowed_origins) })
}

export default function Embed({ loaderData, params }: Route.ComponentProps) {
  const { token } = params
  // What a plugin says may be anything that JSON can hold, which the types of a loader do not know.
  const [view, setView] = useState(loaderData.view as EmbedView | null)
  const [gone, setGone] = useState(loaderData.gone)
  // Whether what is shown may be out of date.
  const [lost, setLost] = useState(false)
  const loaded = loaderData.view

  useEffect(() => {
    if (!loaded) {
      return
    }

    const address = `/api/v1/public/embeds/${encodeURIComponent(token)}/events`
    const allowed = loaded.allowed_origins.join(' ')
    const live = watchEmbed({
      open: mayStreamHere() ? () => new EventSource(address) : null,
      ask: () => askFor(createBrowserClient(), token),
      onView(next) {
        // The browser goes by the policy that the page came with, so it needs the new one.
        if (next.allowed_origins.join(' ') !== allowed) {
          window.location.reload()

          return
        }

        setView(next)
        setLost(false)
      },
      onGone() {
        setView(null)
        setGone(true)
      },
      onLost: () => setLost(true),
    })

    window.addEventListener('online', live.retry)

    return () => {
      window.removeEventListener('online', live.retry)
      live.close()
    }
  }, [loaded, token])

  // The whole page and not only the view, for the policy that comes with it.
  const waiting = !view && !gone

  useEffect(() => {
    if (!waiting) {
      return
    }

    const timer = setTimeout(() => window.location.reload(), RELOAD_MS)

    return () => clearTimeout(timer)
  }, [waiting])

  return (
    <main className="p-2">
      {view ? <EmbedCard view={view} lost={lost} /> : <EmbedMissing gone={gone} />}
    </main>
  )
}
