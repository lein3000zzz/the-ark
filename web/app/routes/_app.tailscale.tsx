import { createServerClient } from '~/api/client'
import { ConnectorPage } from '~/components/connectors/connector-page'
import { ErrorNotice } from '~/components/error-notice'
import { TAILSCALE_FORM } from '~/components/tailscale/tailscale-form'
import { Tailnet } from '~/components/tailscale/tailnet'
import { NO_STORE } from '~/lib/cache'
import { fetchConnectorPage } from '~/lib/connector-page'

import type { Route } from './+types/_app.tailscale'

export const meta: Route.MetaFunction = () => [{ title: 'Tailscale · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request, url }: Route.LoaderArgs) {
  return fetchConnectorPage(
    createServerClient(request),
    'tailscale',
    url.searchParams.get('connector'),
  )
}

export default function TailscalePage({ loaderData }: Route.ComponentProps) {
  return (
    <ConnectorPage
      loaded={loaderData}
      title="Tailscale"
      summary="The devices on the tailnet, exit nodes, and keys that expire."
      form={TAILSCALE_FORM}
      intro={
        <>
          <p>
            The Ark asks the API of Tailscale for the devices, and changes nothing. In the admin
            console, under <i>Settings</i>, make one of these:
          </p>
          <ul className="list-disc space-y-1 pl-5 text-muted-foreground">
            <li>
              An OAuth client that may read devices (
              <code className="lein-code">devices:core:read</code>
              ). It does not expire.
            </li>
            <li>An API key, which lasts 90 days at most and may do all that you may.</li>
          </ul>
        </>
      }
    >
      {(connector, snapshot) => <Tailnet connector={connector} snapshot={snapshot} />}
    </ConnectorPage>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
