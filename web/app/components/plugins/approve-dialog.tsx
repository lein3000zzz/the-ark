import { useState, type FormEvent } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type ExternalPluginBody,
  type ExternalPluginList,
} from '~/api/client'
import { Dialog } from '~/components/dialog'
import { MessageNotice, type Message } from '~/components/form'
import { missingPermissions, needsApproval, PERMISSIONS } from '~/lib/external-plugins'
import { useApi } from '~/lib/use-api'

interface ApproveDialogProps {
  plugin: ExternalPluginBody
  host: ExternalPluginList['host']
  onClose: () => void
  onDone: () => void
}

/** Shows what a plugin asks for. It gets all of that or does not run, so there is nothing to choose. */
export function ApproveDialog({ plugin, host, onClose, onDone }: ApproveDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const [unsandboxed, setUnsandboxed] = useState(plugin.allow_unsandboxed)
  const { id, name, requested_permissions, sha256 } = plugin
  const missing = missingPermissions(plugin)
  // Where the system can lock it in, there is nothing to allow.
  const asksAboutSandbox = !host.sandbox_available || plugin.allow_unsandboxed

  async function submit(event: FormEvent) {
    event.preventDefault()
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/plugins/external/{id}/approve', {
        params: { path: { id } },
        body: { permissions: requested_permissions, allow_unsandboxed: unsandboxed },
      }),
    )

    if (outcome?.ok) {
      onDone()
      onClose()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <Dialog title={`What ${name} may do`} wide onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        {requested_permissions.length === 0 ? (
          <p className="text-sm text-muted-foreground">It asks for no permissions.</p>
        ) : (
          <ul className="grid gap-3">
            {requested_permissions.map((permission) => (
              <li key={permission} className="grid gap-1 border-l-2 border-border pl-3">
                <span className="flex flex-wrap items-center gap-2 text-sm font-medium">
                  {PERMISSIONS[permission].title}
                  <code className="text-xs font-normal text-muted-foreground">{permission}</code>
                  <span
                    className={`lein-chip ${missing.includes(permission) ? 'border-dashed border-warning text-warning' : ''}`}
                  >
                    {missing.includes(permission) ? 'Requested' : 'Approved'}
                  </span>
                </span>
                <span className="text-sm text-muted-foreground">
                  {PERMISSIONS[permission].text}
                </span>
              </li>
            ))}
          </ul>
        )}
        <p className="text-xs break-all text-muted-foreground">
          SHA-256 of its program: <code>{sha256}</code>
        </p>
        {asksAboutSandbox && (
          <div className="lein-notice border-warning">
            <b>Without a sandbox</b>
            <div className="grid gap-3">
              <p>
                {host.sandbox_available
                  ? 'This system locks the plugin in. It was allowed to run without that where it is not possible, which you can take back here.'
                  : 'This system cannot lock the plugin in. It could then read and change every file that The Ark can. Allow this only for a plugin whose code you trust.'}
              </p>
              <label className="flex items-center gap-2">
                <input
                  type="checkbox"
                  checked={unsandboxed}
                  onChange={({ target }) => setUnsandboxed(target.checked)}
                />
                Allow unsandboxed
              </label>
            </div>
          </div>
        )}
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button type="submit" className="lein-button lein-button-primary" aria-busy={busy}>
            {needsApproval(plugin) ? 'Approve' : 'Save'}
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  )
}
