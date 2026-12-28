import { LayoutDashboard, LogOut, Settings } from 'lucide-react'
import type { ReactNode } from 'react'
import { NavLink, Outlet, redirect, useRevalidator } from 'react-router'

import { createServerClient, fetchMeta, fetchSession, type MeReport } from '~/api/client'
import { AppearanceControls } from '~/components/appearance-controls'
import { CommandTrigger } from '~/components/command-trigger'
import { LiveProvider } from '~/components/live-provider'
import { PluginIcon } from '~/components/plugins/plugin-icon'
import { UpdateBanner } from '~/components/update-banner'
import { NO_STORE } from '~/lib/cache'
import { gate } from '~/lib/gate'
import { fetchPlugins, navEntries } from '~/lib/plugins'
import { PluginsContext } from '~/lib/plugins-context'
import { useSignOut } from '~/lib/use-sign-out'

import type { Route } from './+types/_app'

// Rendered for one visitor, with their name: not for any cache.
export const headers: Route.HeadersFunction = () => NO_STORE

/** The one way into the dashboard: every page under this layout runs it first. */
export async function loader({ request, url }: Route.LoaderArgs) {
  const client = createServerClient(request)
  const [installation, session, plugins] = await Promise.all([
    fetchMeta(client),
    fetchSession(client),
    fetchPlugins(client),
  ])
  const result = gate(installation, session, url)

  if (result.state === 'redirect') {
    throw redirect(result.to, { headers: NO_STORE })
  }

  return result.state === 'open'
    ? { me: result.me, mailConfigured: result.mailConfigured, plugins }
    : { me: null, mailConfigured: false, plugins: null }
}

export default function AppLayout({ loaderData }: Route.ComponentProps) {
  const { me, plugins } = loaderData

  return (
    <PluginsContext value={plugins}>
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
          {navEntries(plugins).map(({ path, title, icon }) => (
            <NavItem key={path} to={path} title={title} icon={<PluginIcon name={icon} />} />
          ))}
          <NavItem to="/settings" title="Settings" icon={<Settings size={16} aria-hidden />} />
        </nav>
        <main id="content" className="min-w-0 p-5 md:p-8">
          {me ? (
            <LiveProvider>
              <UpdateBanner />
              <Outlet />
            </LiveProvider>
          ) : (
            <Unavailable />
          )}
        </main>
      </div>
    </PluginsContext>
  )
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

interface NavItemProps {
  to: string
  title: string
  icon: ReactNode
}

function NavItem({ to, title, icon }: NavItemProps) {
  return (
    <NavLink
      to={to}
      end
      className={({ isActive }) =>
        `flex shrink-0 items-center gap-3 border-l-2 px-3 py-2 text-sm hover:text-foreground focus-visible:outline-2 focus-visible:outline-neon ${
          isActive ? 'border-neon text-foreground' : 'border-transparent text-muted-foreground'
        }`
      }
    >
      {icon}
      {title}
    </NavLink>
  )
}
