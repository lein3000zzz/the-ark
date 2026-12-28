import { LayoutDashboard, LogOut, Settings } from 'lucide-react'
import { NavLink, Outlet, redirect, useRevalidator } from 'react-router'

import { createServerClient, fetchMeta, fetchSession, type MeReport } from '~/api/client'
import { AppearanceControls } from '~/components/appearance-controls'
import { CommandTrigger } from '~/components/command-trigger'
import { LiveProvider } from '~/components/live-provider'
import { AlertsNavItem, NavItem } from '~/components/nav-item'
import { PluginIcon } from '~/components/plugins/plugin-icon'
import { PluginsProvider } from '~/components/plugins/plugins-provider'
import { UpdateBanner } from '~/components/update-banner'
import { NO_STORE } from '~/lib/cache'
import { fetchFiring } from '~/lib/firing'
import { gate } from '~/lib/gate'
import { fetchPlugins, navEntries } from '~/lib/plugins'
import { usePluginList } from '~/lib/plugins-context'
import { useSignOut } from '~/lib/use-sign-out'

import type { Route } from './+types/_app'

// Rendered for one visitor, with their name: not for any cache.
export const headers: Route.HeadersFunction = () => NO_STORE

/** The one way into the dashboard: every page under this layout runs it first. */
export async function loader({ request, url }: Route.LoaderArgs) {
  const client = createServerClient(request)
  const [installation, session, plugins, firing] = await Promise.all([
    fetchMeta(client),
    fetchSession(client),
    fetchPlugins(client),
    fetchFiring(client),
  ])
  const result = gate(installation, session, url)

  if (result.state === 'redirect') {
    throw redirect(result.to, { headers: NO_STORE })
  }

  return result.state === 'open'
    ? { me: result.me, mailConfigured: result.mailConfigured, plugins, firing }
    : { me: null, mailConfigured: false, plugins: null, firing: null }
}

export default function AppLayout({ loaderData }: Route.ComponentProps) {
  const { me, plugins, firing } = loaderData

  return (
    // Around the navigation too, which counts what is firing and lists the plugins there are.
    <LiveProvider active={me !== null}>
      <PluginsProvider loaded={plugins}>
        <div className="grid min-h-dvh md:grid-cols-[14rem_minmax(0,1fr)] md:grid-rows-[auto_1fr]">
          <a
            href="#content"
            className="lein-button lein-button-primary absolute top-3 left-3 z-10 not-focus:sr-only"
          >
            Skip to content
          </a>
          <header className="flex flex-wrap items-center justify-between gap-3 border-b border-border px-5 py-3 md:col-span-2">
            <NavLink to="/" end className="flex items-center gap-3 font-medium">
              <img src="/icon.svg" width="28" height="28" alt="" />
              The Ark
            </NavLink>
            <div className="flex flex-wrap items-center gap-2">
              {me && <CommandTrigger />}
              <AppearanceControls />
              {me && <Account me={me} />}
            </div>
          </header>
          <nav
            aria-label="Main"
            className="flex gap-1 overflow-x-auto border-b border-border p-3 md:flex-col md:border-r md:border-b-0"
          >
            <NavItem to="/" title="Overview" icon={<LayoutDashboard size={16} aria-hidden />} />
            <AlertsNavItem firing={firing} />
            <PluginNavItems />
            <NavItem to="/settings" title="Settings" icon={<Settings size={16} aria-hidden />} />
          </nav>
          <main id="content" className="min-w-0 p-5 md:p-8">
            {me ? (
              <>
                <UpdateBanner />
                <Outlet />
              </>
            ) : (
              <Unavailable />
            )}
          </main>
        </div>
      </PluginsProvider>
    </LiveProvider>
  )
}

function PluginNavItems() {
  return navEntries(usePluginList()).map(({ path, title, icon }) => (
    <NavItem key={path} to={path} title={title} icon={<PluginIcon name={icon} />} />
  ))
}

function Account({ me }: { me: MeReport }) {
  const { busy, failure, signOut } = useSignOut()

  return (
    <div className="flex flex-wrap items-center gap-2">
      {failure && (
        <span className="text-sm text-destructive" role="alert">
          {failure}
        </span>
      )}
      <span className="max-w-48 truncate text-sm text-muted-foreground" title={me.user.email}>
        {me.user.display_name}
      </span>
      <button
        type="button"
        className="lein-button lein-button-small"
        aria-busy={busy}
        onClick={() => void signOut()}
      >
        <LogOut size={13} aria-hidden />
        Sign out
      </button>
    </div>
  )
}

/** In place of a page while nobody can say who is signed in. */
function Unavailable() {
  const { state, revalidate } = useRevalidator()

  return (
    <div className="grid max-w-xl justify-items-start gap-4">
      <title>Unavailable · The Ark</title>
      <div className="lein-notice lein-notice-danger w-full" role="alert">
        <b>The Ark cannot be reached</b>
        The API or its database does not answer. Nothing is lost: this page comes back when they do.
      </div>
      <button
        type="button"
        className="lein-button"
        aria-busy={state === 'loading'}
        onClick={() => void revalidate()}
      >
        Try again
      </button>
    </div>
  )
}
