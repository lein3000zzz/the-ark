import { data, redirect } from 'react-router'

import { attempt } from '~/api/attempt'
import { createServerClient, type PluginManifest } from '~/api/client'
import { ConnectorPage } from '~/components/connectors/connector-page'
import { Trouble } from '~/components/connectors/notices'
import { ErrorNotice } from '~/components/error-notice'
import { Orphans } from '~/components/plugins/orphans'
import { PluginActions } from '~/components/plugins/plugin-actions'
import { PluginView } from '~/components/plugins/plugin-view'
import { NO_STORE } from '~/lib/cache'
import { fetchConnectorPage } from '~/lib/connector-page'
import { formOf } from '~/lib/plugin-registry'
import { findPlugin, hasOwnPage, pagePath } from '~/lib/plugins'
import { usePluginList } from '~/lib/plugins-context'

import type { Route } from './+types/_app.plugins.$pluginId'

export const meta: Route.MetaFunction = ({ loaderData }) => [
  { title: `${loaderData?.plugin?.name ?? 'Plugin'} · The Ark` },
]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export async function loader({ request, params, url }: Route.LoaderArgs) {
  const { pluginId } = params

  if (hasOwnPage(pluginId)) {
    throw redirect(pagePath(pluginId) + url.search, { headers: NO_STORE })
  }

  const client = createServerClient(request)
  const [outcome, page] = await Promise.all([
    attempt(client.GET('/api/v1/plugins/{id}', { params: { path: { id: pluginId } } })),
    fetchConnectorPage(client, pluginId, url.searchParams.get('connector')),
  ])

  const missing = !outcome.ok && outcome.status === 404

  // What was connected with a plugin outlasts it.
  if (missing && !page.connectors?.length) {
    throw data(null, { status: 404 })
  }

  return { plugin: outcome.ok ? outcome.data : null, missing, page }
}

/** The page of any plugin that this app has none of its own for. */
export default function PluginPage({ loaderData, params }: Route.ComponentProps) {
  const { page } = loaderData
  const list = usePluginList()
  // It may have been turned on or off since the page was opened.
  const plugin = list ? findPlugin(list.plugins, params.pluginId) : loaderData.plugin

  if (list ? !plugin : loaderData.missing) {
    return <Orphans connectors={page.connectors ?? []} />
  }

  if (!plugin) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        <b>The plugin could not be loaded</b>
        Open this page again to try once more.
      </div>
    )
  }

  return plugin.category === 'connector' ? (
    <ConnectorPage
      // Another plugin starts anew.
      key={plugin.id}
      loaded={page}
      title={plugin.name}
      summary={plugin.description}
      form={formOf(plugin)}
      intro={<p>{plugin.description || `Add a connector for ${plugin.name} to begin.`}</p>}
    >
      {(connector, snapshot, reload) => (
        <>
          <Trouble connector={connector} title="Something is wrong" />
          <PluginView
            connector={connector.id}
            readAt={snapshot.recorded_at}
            actions={plugin.action_specs}
          />
          <PluginActions connector={connector} actions={plugin.action_specs} onDone={reload} />
        </>
      )}
    </ConnectorPage>
  ) : (
    <About plugin={plugin} />
  )
}

/** A plugin that connects to nothing by itself. */
function About({ plugin: { name, description, version } }: { plugin: PluginManifest }) {
  return (
    <header>
      <h1 className="text-2xl font-medium">{name}</h1>
      <p className="mt-1 text-sm text-muted-foreground">{description}</p>
      <p className="mt-3 text-xs text-muted-foreground">Version {version || 'unknown'}</p>
    </header>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
