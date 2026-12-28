import { createServerClient } from '~/api/client'
import { ConnectorPage } from '~/components/connectors/connector-page'
import { ErrorNotice } from '~/components/error-notice'
import { Cluster } from '~/components/proxmox/cluster'
import { PROXMOX_FORM } from '~/components/proxmox/proxmox-form'
import { NO_STORE } from '~/lib/cache'
import { fetchConnectorPage } from '~/lib/connector-page'

import type { Route } from './+types/_app.proxmox'

export const meta: Route.MetaFunction = () => [{ title: 'Proxmox · The Ark' }]

export const headers: Route.HeadersFunction = () => NO_STORE

/** Whether the visitor may see this is up to the layout. Without a session, most of it is null. */
export function loader({ request, url }: Route.LoaderArgs) {
  return fetchConnectorPage(
    createServerClient(request),
    'proxmox',
    url.searchParams.get('connector'),
  )
}

export default function ProxmoxPage({ loaderData }: Route.ComponentProps) {
  return (
    <ConnectorPage
      loaded={loaderData}
      title="Proxmox"
      summary="Nodes, virtual machines and containers, with live usage."
      form={PROXMOX_FORM}
      intro={
        <>
          <p>
            The Ark reads a cluster through any one of its nodes, with an API token. In Proxmox,
            under <i>Datacenter → Permissions</i>:
          </p>
          <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
            <li>Add a user, such as ark@pve, and an API token for it.</li>
            <li>
              Give the user the role PVEAuditor on the path /. The token needs it too, unless its{' '}
              <i>Privilege Separation</i> is off.
            </li>
            <li>
              To start and stop guests from here, give them PVEAuditor and a role with VM.PowerMgmt
              on /vms. Name both, as roles there replace those from above.
            </li>
          </ol>
        </>
      }
    >
      {(connector, snapshot) => <Cluster connector={connector} snapshot={snapshot} />}
    </ConnectorPage>
  )
}

export function ErrorBoundary({ error }: Route.ErrorBoundaryProps) {
  return <ErrorNotice error={error} />
}
