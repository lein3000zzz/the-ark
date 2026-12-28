import { useRevalidator, useRouteLoaderData, useSearchParams } from 'react-router'

import { attempt } from '~/api/attempt'
import { createServerClient } from '~/api/client'
import { AuditTab } from '~/components/settings/audit'
import { BackupTab } from '~/components/settings/backup'
import { MailTab } from '~/components/settings/mail'
import { PluginsTab } from '~/components/settings/plugins'
import { SecurityTab } from '~/components/settings/security'
import { UpdatesTab } from '~/components/settings/updates'
import { Tabs } from '~/components/tabs'
import { AUDIT_PAGE } from '~/lib/audit'
import { NO_STORE } from '~/lib/cache'
import { fetchExternalPlugins } from '~/lib/external-plugins'

import type { Route } from './+types/_app.settings'
import type { loader as appLoader } from './_app'

export const meta: Route.MetaFunction = () => [{ title: 'Settings · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, all of it is null. */
export async function loader({ request }: Route.LoaderArgs) {
  const client = createServerClient(request)
  const [sessions, devices, mail, audit, updates, external] = await Promise.all([
    attempt(client.GET('/api/v1/auth/sessions')),
    attempt(client.GET('/api/v1/auth/devices')),
    attempt(client.GET('/api/v1/settings/mail')),
    attempt(client.GET('/api/v1/audit', { params: { query: { limit: AUDIT_PAGE } } })),
    attempt(client.GET('/api/v1/updates/status')),
    fetchExternalPlugins(client),
  ])

  return {
    sessions: sessions.ok ? sessions.data.sessions : null,
    devices: devices.ok ? devices.data.devices : null,
    mail: mail.ok ? mail.data : null,
    audit: audit.ok ? audit.data : null,
    updates: updates.ok ? updates.data : null,
    external,
  }
}

const TABS = [
  { id: 'security', title: 'Security' },
  { id: 'mail', title: 'Mail' },
  { id: 'plugins', title: 'Plugins' },
  { id: 'updates', title: 'Updates' },
  { id: 'audit', title: 'Audit log' },
  { id: 'backup', title: 'Backup' },
] as const

export default function SettingsPage({ loaderData }: Route.ComponentProps) {
  const app = useRouteLoaderData<typeof appLoader>('routes/_app')
  const [params, setParams] = useSearchParams()
  const { state } = useRevalidator()
  const selected = TABS.find(({ id }) => id === params.get('tab'))?.id ?? 'security'
  const me = app?.me

  function select(tab: string) {
    // Another tab opens at once, with what is there. Not the log, which grows by itself, nor
    // while something is being loaded again, as changing the address cancels that.
    const fresh = tab === 'audit' || state === 'loading'

    setParams(
      { tab },
      {
        replace: true,
        preventScrollReset: true,
        defaultShouldRevalidate: fresh ? undefined : false,
      },
    )
  }

  if (!me) {
    return null
  }

  return (
    <div className="grid max-w-5xl grid-cols-1 gap-6">
      <header>
        <h1 className="text-2xl font-medium">Settings</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          How you sign in, how The Ark sends mail, which plugins and which version run, and what has
          happened.
        </p>
      </header>
      <Tabs label="Settings" tabs={[...TABS]} selected={selected} onSelect={select}>
        {selected === 'security' && (
          <SecurityTab
            me={me}
            mailConfigured={app.mailConfigured}
            sessions={loaderData.sessions}
            devices={loaderData.devices}
          />
        )}
        {selected === 'mail' && <MailTab mail={loaderData.mail} email={me.user.email} />}
        {selected === 'plugins' && <PluginsTab external={loaderData.external} />}
        {selected === 'updates' && (
          <UpdatesTab updates={loaderData.updates} mailConfigured={app.mailConfigured} />
        )}
        {selected === 'audit' && <AuditTab first={loaderData.audit} />}
        {selected === 'backup' && <BackupTab />}
      </Tabs>
    </div>
  )
}
