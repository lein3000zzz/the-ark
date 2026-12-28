import { useMemo, useState, useSyncExternalStore } from 'react'
import { useRevalidator, useSearchParams } from 'react-router'

import { createServerClient } from '~/api/client'
import { ChannelsTab } from '~/components/alerts/channels'
import { IncidentsTab } from '~/components/alerts/incidents'
import { QuietTab } from '~/components/alerts/quiet'
import { RuleDialog } from '~/components/alerts/rule-dialog'
import { RulesTab } from '~/components/alerts/rules'
import { ErrorNotice } from '~/components/error-notice'
import { Tabs } from '~/components/tabs'
import { readPrefill } from '~/lib/alert-link'
import { alertSources, fetchAlertsPage } from '~/lib/alerts'
import { NO_STORE } from '~/lib/cache'
import { usePlugins } from '~/lib/plugins-context'
import { useAlerts } from '~/lib/use-alerts'
import { useNow } from '~/lib/use-now'

import type { Route } from './+types/_app.alerts'

export const meta: Route.MetaFunction = () => [{ title: 'Alerts · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, all of it is null. */
export async function loader({ request }: Route.LoaderArgs) {
  const data = await fetchAlertsPage(createServerClient(request))

  return { data, loadedAt: new Date().toISOString() }
}

const TABS = [
  { id: 'incidents', title: 'Incidents' },
  { id: 'rules', title: 'Rules' },
  { id: 'channels', title: 'Channels' },
  { id: 'quiet', title: 'Quiet hours & heartbeat' },
] as const

const never = () => () => {}

type Open = { what: 'new' } | { what: 'edit'; id: string } | null

export default function AlertsPage({ loaderData }: Route.ComponentProps) {
  const { data, reload, loadOlder } = useAlerts(loaderData.data)
  const now = useNow(loaderData.loadedAt)
  const plugins = usePlugins()
  const [params, setParams] = useSearchParams()
  const { state } = useRevalidator()
  const [open, setOpen] = useState<Open>(null)
  // The server has no page to open a dialog on.
  const ready = useSyncExternalStore(
    never,
    () => true,
    () => false,
  )
  const names = useMemo(() => ({ sources: alertSources(data), plugins }), [data, plugins])
  const selected = TABS.find(({ id }) => id === params.get('tab'))?.id ?? 'incidents'
  const asked = ready && params.get('new') === '1'
  const edited = open?.what === 'edit' && data.rules?.find(({ id }) => id === open.id)

  function select(tab: string) {
    setParams(
      { tab },
      {
        replace: true,
        preventScrollReset: true,
        // Not while something is loaded again, as changing the address cancels that.
        defaultShouldRevalidate: state === 'loading' ? undefined : false,
      },
    )
  }

  function start(next: Open) {
    setOpen(next)
    // What there is to look at was last measured when the page was loaded.
    void reload(['signals'])
  }

  function close() {
    setOpen(null)

    // Or the dialog would open again with the next look at this address.
    if (params.has('new')) {
      select('rules')
    }
  }

  return (
    <div className="grid grid-cols-[minmax(0,1fr)] gap-6">
      <header>
        <h1 className="text-2xl font-medium">Alerts</h1>
        <p className="mt-1 text-sm text-muted-foreground">
          What you want to be told of, where it goes, and what has happened.
        </p>
      </header>
      <Tabs label="Alerts" tabs={[...TABS]} selected={selected} onSelect={select}>
        {selected === 'incidents' && (
          <IncidentsTab
            data={data}
            names={names}
            now={now}
            onReload={(parts) => void reload(parts)}
            onOlder={loadOlder}
            onOpen={select}
          />
        )}
        {selected === 'rules' && (
          <RulesTab
            data={data}
            names={names}
            now={now}
            onReload={(parts) => void reload(parts)}
            onNew={() => start({ what: 'new' })}
            onEdit={(id) => start({ what: 'edit', id })}
          />
        )}
        {selected === 'channels' && (
          <ChannelsTab
            list={data.channels}
            now={now}
            onReload={() => void reload(['channels', 'rules'])}
          />
        )}
        {selected === 'quiet' && (
          <QuietTab settings={data.settings} onReload={() => void reload(['settings'])} />
        )}
      </Tabs>

      {(open?.what === 'new' || edited || (asked && !open)) && (
        <RuleDialog
          rule={edited || null}
          prefill={asked ? readPrefill(params) : null}
          names={names}
          arkEvents={data.signals?.ark_events ?? []}
          known={data.signals !== null}
          channels={data.channels?.channels ?? null}
          onClose={close}
          onSaved={() => void reload(['rules', 'pack'])}
        />
      )}
    </div>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
