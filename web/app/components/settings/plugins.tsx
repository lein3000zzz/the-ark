import { FolderSearch, Upload } from 'lucide-react'
import { useEffect, useMemo, useRef, useState, type ChangeEvent } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type ExternalPluginBody,
  type ExternalPluginList,
  type PluginManifest,
} from '~/api/client'
import { MessageNotice, type Message } from '~/components/form'
import { ApproveDialog } from '~/components/plugins/approve-dialog'
import { UninstallDialog } from '~/components/plugins/uninstall-dialog'
import {
  CATEGORIES,
  fetchExternalPlugins,
  isUnsandboxed,
  needsApproval,
  scanSummary,
  STATUSES,
  UPLOAD_TIMEOUT_MS,
} from '~/lib/external-plugins'
import { formatDateTime } from '~/lib/health'
import { usePlugins } from '~/lib/plugins-context'
import { useApi } from '~/lib/use-api'
import { useLive, type LiveSource } from '~/lib/use-live'

const SHOWN_DIGITS = 12
const MEGABYTE = 1024 * 1024

export function PluginsTab({ external }: { external: ExternalPluginList | null }) {
  const builtin = usePlugins().filter(({ source }) => source === 'builtin')

  return (
    <div className="grid grid-cols-1 gap-8">
      <External loaded={external} />
      <section className="grid grid-cols-1 gap-3" aria-labelledby="builtin-plugins">
        <div>
          <h2 id="builtin-plugins" className="font-medium">
            Built-in plugins
          </h2>
          <p className="mt-1 text-sm text-muted-foreground">
            They come with The Ark, are updated along with it, and are always there.
          </p>
        </div>
        <ul className="grid grid-cols-1 gap-3 md:grid-cols-2">
          {builtin.map((plugin) => (
            <Builtin key={plugin.id} plugin={plugin} />
          ))}
        </ul>
      </section>
    </div>
  )
}

function Builtin({ plugin }: { plugin: PluginManifest }) {
  const { name, version, description, category, capabilities } = plugin

  return (
    <li className="lein-box grid content-start gap-2 p-4">
      <div className="flex flex-wrap items-baseline justify-between gap-2">
        <h3 className="text-sm font-medium">{name}</h3>
        <span className="text-xs text-muted-foreground">
          {CATEGORIES[category]}
          {version && ` · ${version}`}
        </span>
      </div>
      {description && <p className="text-xs text-muted-foreground">{description}</p>}
      <p className="flex flex-wrap gap-1.5" aria-label="What it can do">
        {capabilities.map((capability) => (
          <span key={capability} className="lein-chip">
            {capability.replaceAll('_', ' ')}
          </span>
        ))}
      </p>
    </li>
  )
}

type Open = { what: 'approve' | 'uninstall'; id: string } | null

function External({ loaded }: { loaded: ExternalPluginList | null }) {
  const source = useMemo<LiveSource<ExternalPluginList | null, 'list'>>(
    () => ({
      stale: ({ name }) => (name === 'plugins.changed' || name === 'resync' ? ['list'] : []),
      apply: (list) => list,
      async load() {
        const fresh = await fetchExternalPlugins(createBrowserClient())

        return (list) => fresh ?? list
      },
    }),
    [],
  )
  const { data: list, reload } = useLive(loaded, source)
  const [open, setOpen] = useState<Open>(null)
  const about = open && list?.plugins.find(({ id }) => id === open.id)
  const refresh = () => void reload(['list'])

  // What the page was opened with may be old by the time that somebody comes to this tab.
  useEffect(() => {
    void reload(['list'])
  }, [reload])

  if (!list) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        <b>The external plugins could not be loaded</b>
        <span>
          <button type="button" className="lein-button lein-button-small mt-2" onClick={refresh}>
            Try again
          </button>
        </span>
      </div>
    )
  }

  const { host, plugins } = list

  return (
    <section className="grid grid-cols-1 gap-4" aria-labelledby="external-plugins">
      <div>
        <h2 id="external-plugins" className="font-medium">
          External plugins
        </h2>
        <p className="mt-1 text-sm text-muted-foreground">
          Programs of others. Each runs as a process of its own, gets none of the secrets of The
          Ark, and does nothing before you have looked at what it asks for.
        </p>
      </div>
      <HostStrip host={host} />
      {host.plugins_dir_configured && <Intake limit={host.max_bundle_bytes} onDone={refresh} />}
      {host.plugins_dir_configured && plugins.length === 0 && (
        <p className="text-sm text-muted-foreground">None are installed.</p>
      )}
      {plugins.length > 0 && (
        <ul className="grid grid-cols-1 gap-4">
          {plugins.map((plugin) => (
            <Installed
              key={plugin.id}
              plugin={plugin}
              host={host}
              onOpen={(what) => setOpen({ what, id: plugin.id })}
              onDone={refresh}
            />
          ))}
        </ul>
      )}
      {open?.what === 'approve' && about && (
        <ApproveDialog plugin={about} host={host} onClose={() => setOpen(null)} onDone={refresh} />
      )}
      {open?.what === 'uninstall' && about && (
        <UninstallDialog plugin={about} onClose={() => setOpen(null)} onDone={refresh} />
      )}
    </section>
  )
}

/** What this server can do with plugins, which is up to how it is set up. */
function HostStrip({ host }: { host: ExternalPluginList['host'] }) {
  const { plugins_dir_configured, sandbox_available, signature_required } = host

  return (
    <>
      <dl className="lein-facts">
        <Fact label="Directory" good={plugins_dir_configured}>
          {plugins_dir_configured ? 'Configured' : 'Not configured'}
        </Fact>
        <Fact label="Sandbox" good={sandbox_available}>
          {sandbox_available ? 'Available' : 'Not available'}
        </Fact>
        <Fact label="Signatures" good>
          {signature_required ? 'Required' : 'Not required'}
        </Fact>
      </dl>
      {!plugins_dir_configured && (
        <div className="lein-notice">
          <b>There is no directory for plugins</b>
          <span>
            Set <code className="lein-code">ARK_PLUGINS_DIR</code> to install any. The
            docker-compose.yml of this version does that. An installation that was updated from an
            older one needs the new file.
          </span>
        </div>
      )}
      {plugins_dir_configured && !sandbox_available && (
        <div className="lein-notice border-warning">
          <b>This system cannot lock plugins in</b>
          <span>
            Its kernel has no Landlock or seccomp, or the container does not let them through. A
            plugin runs only if you allow it to do so without a sandbox.
          </span>
        </div>
      )}
    </>
  )
}

function Fact({ label, good, children }: { label: string; good: boolean; children: string }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd className={good ? '' : 'text-warning'}>{children}</dd>
    </div>
  )
}

/** How plugins get here: as a bundle, or by themselves into the directory. */
function Intake({ limit, onDone }: { limit: number; onDone: () => void }) {
  const picker = useRef<HTMLInputElement>(null)
  const { busy, run } = useApi()
  const [doing, setDoing] = useState<'upload' | 'scan' | null>(null)
  const [message, setMessage] = useState<Message | null>(null)

  async function upload(event: ChangeEvent<HTMLInputElement>) {
    const input = event.currentTarget
    const file = input.files?.[0]

    if (!file || busy) {
      return
    }

    setMessage(null)

    if (file.size > limit) {
      setMessage({
        kind: 'failed',
        text: `A bundle can have at most ${Math.floor(limit / MEGABYTE)} MB.`,
      })
      input.value = ''

      return
    }

    setDoing('upload')

    const outcome = await run(() =>
      createBrowserClient(UPLOAD_TIMEOUT_MS).POST('/api/v1/plugins/external/install', {
        // The schema has a text for what is sent as it is.
        body: file as unknown as string,
        bodySerializer: (body: unknown) => body as File,
        headers: { 'Content-Type': 'application/gzip' },
      }),
    )

    // Choosing the same file again sends it again.
    input.value = ''
    setDoing(null)

    if (outcome?.ok) {
      const { name, version } = outcome.data

      setMessage({
        kind: 'done',
        text: `${name} ${version} is installed.${
          needsApproval(outcome.data) ? ' Review its permissions to turn it on.' : ''
        }`,
      })
      onDone()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  async function scan() {
    setMessage(null)
    setDoing('scan')

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/plugins/external/scan'),
    )

    setDoing(null)

    if (outcome?.ok) {
      const { added, updated, problems } = outcome.data

      setMessage({
        kind: problems.length > 0 ? 'failed' : 'done',
        text: scanSummary(added, updated, problems),
      })
      onDone()
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <div className="grid grid-cols-1 gap-3">
      <div className="flex flex-wrap items-center gap-2">
        <input
          ref={picker}
          type="file"
          accept=".gz,.tgz,application/gzip"
          className="sr-only"
          tabIndex={-1}
          aria-label="Bundle"
          onChange={(event) => void upload(event)}
        />
        <button
          type="button"
          className="lein-button"
          aria-busy={doing === 'upload'}
          onClick={() => !busy && picker.current?.click()}
        >
          <Upload size={14} aria-hidden />
          Upload bundle (.tar.gz)
        </button>
        <button
          type="button"
          className="lein-button"
          aria-busy={doing === 'scan'}
          onClick={() => !busy && void scan()}
        >
          <FolderSearch size={14} aria-hidden />
          Scan directory
        </button>
      </div>
      <MessageNotice message={message} />
    </div>
  )
}

const TONES = {
  good: 'lein-chip-strong lein-chip-live',
  quiet: '',
  waiting: 'border-dashed border-warning text-warning',
  bad: 'border-destructive text-destructive',
}

interface InstalledProps {
  plugin: ExternalPluginBody
  host: ExternalPluginList['host']
  onOpen: (what: 'approve' | 'uninstall') => void
  onDone: () => void
}

function Installed({ plugin, host, onOpen, onDone }: InstalledProps) {
  const { id, name, version, description, category, status, sha256, signed, last_error } = plugin
  const { label, tone } = STATUSES[status]

  return (
    <li className="lein-box grid grid-cols-1 gap-3 p-4" aria-label={name}>
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="grid min-w-0 gap-1">
          <h3 className="text-sm font-medium break-words">{name}</h3>
          <p className="text-xs break-words text-muted-foreground">
            <code>{id}</code> · {version} · {CATEGORIES[category]}
          </p>
        </div>
        <p className="flex flex-wrap gap-1.5">
          <Sandbox plugin={plugin} host={host} />
          <span className={`lein-chip shrink-0 ${TONES[tone]}`}>{label}</span>
        </p>
      </div>
      {description && <p className="text-sm text-muted-foreground">{description}</p>}
      {last_error && (
        <p className="text-xs break-words text-destructive">
          <span className="sr-only">Why it does not run: </span>
          {last_error}
        </p>
      )}
      <p className="flex flex-wrap gap-x-4 gap-y-1 text-xs text-muted-foreground">
        <span title={sha256}>
          SHA-256 <code>{sha256.slice(0, SHOWN_DIGITS)}</code>
        </span>
        <span>{signed ? 'Signed' : 'Not signed'}</span>
        {plugin.last_started_at && (
          <span>Last started {formatDateTime(plugin.last_started_at)}</span>
        )}
      </p>
      <Controls plugin={plugin} onOpen={onOpen} onDone={onDone} />
    </li>
  )
}

function Sandbox({ plugin, host }: Pick<InstalledProps, 'plugin' | 'host'>) {
  if (isUnsandboxed(plugin, host)) {
    return <span className="lein-chip shrink-0 border-warning text-warning">Unsandboxed</span>
  }

  return plugin.status === 'running' ? <span className="lein-chip shrink-0">Sandboxed</span> : null
}

function Controls({ plugin, onOpen, onDone }: Omit<InstalledProps, 'host'>) {
  const { busy, run } = useApi()
  const [doing, setDoing] = useState<'enable' | 'disable' | 'restart' | null>(null)
  const [message, setMessage] = useState<Message | null>(null)
  const { id, name, enabled } = plugin
  const waiting = needsApproval(plugin)

  async function act(action: 'enable' | 'disable' | 'restart') {
    if (busy) {
      return
    }

    setMessage(null)
    setDoing(action)

    const client = createBrowserClient(CONNECTOR_TIMEOUT_MS)
    const params = { params: { path: { id } } }
    const outcome = await run(() => {
      switch (action) {
        case 'enable':
          return client.POST('/api/v1/plugins/external/{id}/enable', params)
        case 'disable':
          return client.POST('/api/v1/plugins/external/{id}/disable', params)
        case 'restart':
          return client.POST('/api/v1/plugins/external/{id}/restart', params)
      }
    })

    setDoing(null)

    if (outcome?.ok) {
      setMessage({ kind: 'done', text: `${name} ${action === 'disable' ? 'is off' : 'runs'}.` })
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }

    onDone()
  }

  return (
    <>
      <MessageNotice message={message} />
      <div className="flex flex-wrap items-center gap-2">
        <button
          type="button"
          className={`lein-button lein-button-small ${waiting ? 'lein-button-primary' : ''}`}
          aria-label={`Review the permissions of ${name}`}
          onClick={() => onOpen('approve')}
        >
          Review permissions
        </button>
        {!waiting && (
          // The same button for both, so that it keeps the focus of the keyboard.
          <Action
            label={enabled ? 'Disable' : 'Enable'}
            name={name}
            busy={doing === 'enable' || doing === 'disable'}
            onClick={() => void act(enabled ? 'disable' : 'enable')}
          />
        )}
        {enabled && (
          <Action
            label="Restart"
            name={name}
            busy={doing === 'restart'}
            onClick={() => void act('restart')}
          />
        )}
        <Action label="Uninstall" name={name} busy={false} onClick={() => onOpen('uninstall')} />
      </div>
    </>
  )
}

interface ActionProps {
  label: string
  /** What it is done to, for those who cannot see where the button is. */
  name: string
  busy: boolean
  onClick: () => void
}

function Action({ label, name, busy, onClick }: ActionProps) {
  return (
    <button
      type="button"
      className="lein-button lein-button-small"
      aria-label={`${label} ${name}`}
      aria-busy={busy}
      onClick={onClick}
    >
      {label}
    </button>
  )
}
