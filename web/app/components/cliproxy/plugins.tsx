import type { CLIProxyPlugin } from '~/lib/cliproxy'

/** The plugins of the proxy. */
export function Plugins({ plugins }: { plugins: CLIProxyPlugin[] }) {
  return (
    <section
      className="lein-box grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 p-5"
      aria-labelledby="plugins-title"
    >
      <h2 id="plugins-title" className="font-medium">
        Plugins
      </h2>
      {plugins.length === 0 ? (
        <p className="text-sm text-muted-foreground">
          The proxy has no plugins, or its version does not say.
        </p>
      ) : (
        <div className="overflow-x-auto">
          <table className="lein-table">
            <thead>
              <tr>
                <th scope="col">Plugin</th>
                <th scope="col">Version</th>
                <th scope="col">Status</th>
                <th scope="col" className="lein-table-number">
                  Priority
                </th>
                <th scope="col">Supports</th>
              </tr>
            </thead>
            <tbody>
              {plugins.map((plugin) => (
                <tr key={plugin.id}>
                  <th scope="row" className="min-w-40 break-words">
                    {plugin.name}
                    {plugin.name !== plugin.id && (
                      <code className="lein-code block text-muted-foreground">{plugin.id}</code>
                    )}
                  </th>
                  <td className="whitespace-nowrap">{plugin.version || '–'}</td>
                  <td className="whitespace-nowrap">
                    <State plugin={plugin} />
                  </td>
                  <td className="lein-table-number">{plugin.priority ?? '–'}</td>
                  <td>
                    <span className="flex flex-wrap gap-1">
                      {plugin.supports_oauth && <span className="lein-chip">OAuth</span>}
                      {plugin.supports_quota && (
                        <span className="lein-chip">
                          {['Quota', plugin.quota_provider].filter(Boolean).join(': ')}
                        </span>
                      )}
                      {!plugin.supports_oauth && !plugin.supports_quota && '–'}
                    </span>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}

function State({ plugin: { enabled, effective_enabled } }: { plugin: CLIProxyPlugin }) {
  if (effective_enabled) {
    return <span className="lein-chip lein-chip-strong lein-chip-live">Enabled</span>
  }

  return enabled ? (
    <span
      className="lein-chip border-destructive text-destructive"
      title="It is turned on, but all plugins are off or it could not be loaded."
    >
      Not running
    </span>
  ) : (
    <span className="lein-chip">Disabled</span>
  )
}
