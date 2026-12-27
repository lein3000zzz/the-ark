import { createServerClient } from '~/api/client'
import { ConnectorPage } from '~/components/connectors/connector-page'
import { ErrorNotice } from '~/components/error-notice'
import { Board } from '~/components/grafana/board'
import { GRAFANA_FORM } from '~/components/grafana/grafana-form'
import { NO_STORE } from '~/lib/cache'
import { fetchConnectorPage } from '~/lib/connector-page'

import type { Route } from './+types/_app.grafana'

export const meta: Route.MetaFunction = () => [{ title: 'Grafana · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request, url }: Route.LoaderArgs) {
  return fetchConnectorPage(
    createServerClient(request),
    'grafana',
    url.searchParams.get('connector'),
  )
}

export default function GrafanaPage({ loaderData }: Route.ComponentProps) {
  return (
    <ConnectorPage
      loaded={loaderData}
      title="Grafana"
      summary="Alerts, dashboards, and numbers from the data sources of Grafana."
      form={GRAFANA_FORM}
      intro={
        <>
          <p>
            The Ark reads from Grafana with the token of a service account, and changes nothing. In
            Grafana, under <i>Administration → Users and access → Service accounts</i>:
          </p>
          <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
            <li>Add a service account with the role Viewer.</li>
            <li>Add a token to it, and enter that here.</li>
            <li>
              Then choose the metrics to show. Once Grafana was read, its data sources are suggested
              for them.
            </li>
          </ol>
        </>
      }
    >
      {(connector, snapshot) => <Board connector={connector} snapshot={snapshot} />}
    </ConnectorPage>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
