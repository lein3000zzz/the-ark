import { createServerClient } from '~/api/client'
import { CLIPROXY_FORM } from '~/components/cliproxy/cliproxy-form'
import { Proxy } from '~/components/cliproxy/proxy'
import { ConnectorPage } from '~/components/connectors/connector-page'
import { ErrorNotice } from '~/components/error-notice'
import { NO_STORE } from '~/lib/cache'
import { fetchConnectorPage } from '~/lib/connector-page'

import type { Route } from './+types/_app.cliproxy'

export const meta: Route.MetaFunction = () => [{ title: 'CLIProxy · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request, url }: Route.LoaderArgs) {
  return fetchConnectorPage(
    createServerClient(request),
    'cliproxy',
    url.searchParams.get('connector'),
  )
}

export default function CLIProxyPage({ loaderData }: Route.ComponentProps) {
  return (
    <ConnectorPage
      loaded={loaderData}
      title="CLIProxy"
      summary="Accounts, what is left of their quotas, and the requests of the proxy."
      form={CLIPROXY_FORM}
      intro={
        <>
          <p>
            The Ark reads from the management API of CLIProxyAPI, and changes nothing. It is off
            until there is a key for it. In the settings of the proxy, under{' '}
            <code className="lein-code">remote-management</code>:
          </p>
          <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
            <li>
              Set <code className="lein-code">secret-key</code> to a long password, and enter the
              same one here.
            </li>
            <li>
              Set <code className="lein-code">allow-remote</code> to true, unless The Ark connects
              from the very machine the proxy runs on.
            </li>
          </ol>
        </>
      }
    >
      {(connector, snapshot) => <Proxy connector={connector} snapshot={snapshot} />}
    </ConnectorPage>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
