import { start } from 'lein3000-ui'
import { useEffect, useState, type ReactNode } from 'react'
import { Links, Meta, Outlet, Scripts, ScrollRestoration, useRouteLoaderData } from 'react-router'

import type { Route } from './+types/root'
import './app.css'
import { ErrorNotice } from './components/error-notice'
import { DEFAULT_APPEARANCE, serializeAppearance, type Appearance } from './lib/appearance'
import { AppearanceContext } from './lib/appearance-context'
import { documentAttributes, documentLook, type DocumentLook } from './lib/document'

export const links: Route.LinksFunction = () => [
  { rel: 'icon', href: '/icon.svg', type: 'image/svg+xml' },
]

export function loader({ request }: Route.LoaderArgs) {
  return { look: documentLook(request) }
}

export function Layout({ children }: { children: ReactNode }) {
  const data = useRouteLoaderData<typeof loader>('root')
  // What was chosen since the page was loaded.
  const [chosen, setChosen] = useState<Appearance | null>(null)
  const look: DocumentLook = {
    ...DEFAULT_APPEARANCE,
    accent: null,
    surface: null,
    ...data?.look,
    ...chosen,
  }
  const { theme, palette } = look
  const appearance = {
    appearance: { theme, palette },
    choose(next: Appearance) {
      document.cookie = serializeAppearance(next, window.location.protocol === 'https:')
      setChosen(next)
    },
  }

  return (
    <html lang="en" {...documentAttributes(look)}>
      <head>
        <meta charSet="utf-8" />
        <meta name="viewport" content="width=device-width, initial-scale=1" />
        <Meta />
        <Links />
      </head>
      <body>
        <AppearanceContext value={appearance}>{children}</AppearanceContext>
        <ScrollRestoration />
        <Scripts />
      </body>
    </html>
  )
}

export default function App() {
  useEffect(() => start(), [])

  return <Outlet />
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return (
    <main className="mx-auto max-w-xl p-6">
      <title>Error · The Ark</title>
      <ErrorNotice error={error} />
    </main>
  )
}
