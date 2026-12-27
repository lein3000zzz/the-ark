import { RefreshCw } from 'lucide-react'
import { useState, type FormEvent, type ReactNode } from 'react'

import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type UpdateJobBody,
  type UpdateReport,
} from '~/api/client'
import { Dialog } from '~/components/dialog'
import { ExternalLink } from '~/components/external-link'
import { MessageNotice, type Message } from '~/components/form'
import { SwitchField } from '~/components/form-switch'
import { Markdown } from '~/components/markdown'
import { formatDateTime } from '~/lib/health'
import { manualCommands, outcomeOf, standingOf, type Standing } from '~/lib/updates'
import { useApi } from '~/lib/use-api'
import { useUpdates } from '~/lib/use-updates'

const STANDINGS: Record<Standing, { label: string; strong: boolean }> = {
  available: { label: 'Update available', strong: true },
  current: { label: 'Up to date', strong: false },
  'own-build': { label: 'Own build', strong: false },
  unknown: { label: 'No release known', strong: false },
}

interface UpdatesTabProps {
  updates: UpdateReport | null
  mailConfigured: boolean
}

export function UpdatesTab({ updates, mailConfigured }: UpdatesTabProps) {
  const { report, away, show, merge, refresh } = useUpdates(updates)
  // What this very page came from. After an update, that is gone.
  const [loadedFrom] = useState(updates?.current_version)

  if (!report) {
    return (
      <div className="lein-notice lein-notice-danger" role="alert">
        What is known about updates could not be loaded. Reload the page.
      </div>
    )
  }

  return (
    <div className="grid grid-cols-1 gap-6">
      {loadedFrom !== undefined && report.current_version !== loadedFrom && (
        <output className="lein-notice">
          <b>The Ark now runs {report.current_version}</b>
          <span>
            This page is still that of {loadedFrom}.{' '}
            <button
              type="button"
              className="cursor-pointer underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-neon"
              onClick={() => window.location.reload()}
            >
              Reload it
            </button>
          </span>
        </output>
      )}
      <Job job={report.job} away={away} />
      <div className="grid items-start gap-6 lg:grid-cols-[3fr_2fr]">
        <Latest
          report={report}
          onReport={show}
          onStarted={(job) => merge({ job })}
          onUnclear={refresh}
        />
        <Notifications
          notifications={report.notifications}
          mailConfigured={mailConfigured}
          onSaved={(notifications) => merge({ notifications })}
        />
      </div>
    </div>
  )
}

interface LatestProps {
  report: UpdateReport
  onReport: (report: UpdateReport) => void
  onStarted: (job: UpdateJobBody) => void
  /** Called when nobody knows whether an update has begun. */
  onUnclear: () => Promise<void>
}

function Latest({ report, onReport, onStarted, onUnclear }: LatestProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)
  const [asking, setAsking] = useState(false)
  const { latest } = report
  const standing = standingOf(report)
  const locked = report.job.status === 'running' || !report.updater_reachable

  async function check() {
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/updates/check'),
    )

    if (outcome?.ok) {
      onReport(outcome.data)
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <section className="lein-box grid grid-cols-1 gap-4 p-5">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="font-medium">Version</h2>
        <span
          className={`lein-chip ${STANDINGS[standing].strong ? 'lein-chip-strong lein-chip-live' : ''}`}
        >
          {STANDINGS[standing].label}
        </span>
      </div>
      <dl className="lein-facts">
        <Fact label="This installation">{report.current_version}</Fact>
        <Fact label="Latest release">
          {latest
            ? `${latest.version}, published ${formatDateTime(latest.published_at)}`
            : 'None known'}
        </Fact>
        <Fact label="Last checked">
          {report.last_checked_at ? formatDateTime(report.last_checked_at) : 'Never'}
        </Fact>
      </dl>
      {report.check_error && (
        <div className="lein-notice lein-notice-danger" role="alert">
          <b>The last check failed</b>
          <span className="break-words">{report.check_error}</span>
        </div>
      )}
      {standing === 'own-build' && (
        <p className="text-sm text-muted-foreground">
          This is a build of its own, not a release, so there is nothing to compare. Update it the
          way it was built.
        </p>
      )}
      <MessageNotice message={message} />
      <div className="flex flex-wrap items-center gap-2">
        {latest && report.update_available && report.updater_configured && (
          <button
            type="button"
            className="lein-button lein-button-primary"
            // Not disabled, as the dialog gives the keyboard's focus back to it.
            aria-disabled={locked}
            onClick={() => !locked && setAsking(true)}
          >
            Update to v{latest.version}
          </button>
        )}
        <button type="button" className="lein-button" aria-busy={busy} onClick={() => void check()}>
          <RefreshCw size={14} aria-hidden />
          Check now
        </button>
      </div>
      <UpdaterNotice report={report} />
      {latest && (
        <div className="grid grid-cols-1 gap-3 border-t border-border pt-4">
          <div className="flex flex-wrap items-baseline justify-between gap-3">
            <h3 className="font-medium">{latest.title}</h3>
            <span className="text-sm">
              <ExternalLink to={latest.html_url}>
                {latest.html_url ? 'View on GitHub' : ''}
              </ExternalLink>
            </span>
          </div>
          {latest.notes.trim() ? (
            <Markdown source={latest.notes} />
          ) : (
            <p className="text-sm text-muted-foreground">This release has no notes.</p>
          )}
        </div>
      )}
      {asking && latest && (
        <ConfirmDialog
          from={report.current_version}
          version={latest.version}
          onClose={() => setAsking(false)}
          onStarted={onStarted}
          onUnclear={onUnclear}
        />
      )}
    </section>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div>
      <dt>{label}</dt>
      <dd>{children}</dd>
    </div>
  )
}

/** What keeps updates from being started here, and what to do about it. */
function UpdaterNotice({ report }: { report: UpdateReport }) {
  if (report.updater_configured) {
    // It is replaced as well during an update.
    return report.updater_reachable || report.job.status === 'running' ? null : (
      <div className="lein-notice lein-notice-danger" role="alert">
        <b>Updates cannot be started</b>
        <span className="break-words">
          {report.updater_error ?? 'The updater does not answer'}.
        </span>
      </div>
    )
  }

  return (
    <div className="lein-notice">
      <b>No updater is set up</b>
      <div className="grid grid-cols-1 gap-3">
        <p>
          To update from here, set <code className="lein-code">ARK_UPDATER_TOKEN</code> in{' '}
          <code className="lein-code">.env</code> to the output of{' '}
          <code className="lein-code">openssl rand -hex 32</code>, and start the stack with{' '}
          <code className="lein-code">--profile updater</code> as well.
        </p>
        {report.update_available && report.latest && (
          <>
            <p>Or update by hand, on the machine:</p>
            <pre className="lein-code overflow-x-auto">{manualCommands(report.latest.version)}</pre>
          </>
        )}
      </div>
    </div>
  )
}

interface ConfirmDialogProps {
  from: string
  version: string
  onClose: () => void
  onStarted: (job: UpdateJobBody) => void
  onUnclear: () => Promise<void>
}

function ConfirmDialog({ from, version, onClose, onStarted, onUnclear }: ConfirmDialogProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function submit(event: FormEvent) {
    event.preventDefault()
    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient(CONNECTOR_TIMEOUT_MS).POST('/api/v1/updates/apply', {
        body: { version },
      }),
    )

    if (outcome?.ok) {
      onStarted(outcome.data)
      onClose()
    } else if (outcome) {
      setMessage({
        kind: 'failed',
        text:
          outcome.status === 0
            ? 'There was no answer. The update may have begun all the same: close this and look.'
            : outcome.message,
      })
      await onUnclear()
    }
  }

  return (
    <Dialog title={`Update to v${version}?`} onClose={onClose}>
      <form method="post" className="grid gap-4" onSubmit={(event) => void submit(event)}>
        <div className="grid gap-2 text-sm text-muted-foreground">
          <p>
            The images are pulled first. Then the API, the web app and the proxy are replaced, and
            The Ark is away for a moment. If {version} does not work, {from} comes back by itself.
          </p>
          <p>The database stays as it is, so have a backup of it if the notes ask for one.</p>
        </div>
        <MessageNotice message={message} />
        <div className="flex flex-wrap items-center gap-2">
          <button type="submit" className="lein-button lein-button-primary" aria-busy={busy}>
            Update
          </button>
          <button type="button" className="lein-button lein-button-quiet" onClick={onClose}>
            Cancel
          </button>
        </div>
      </form>
    </Dialog>
  )
}

/** The update that is running, or how the last one went. */
function Job({ job, away }: { job: UpdateJobBody; away: boolean }) {
  if (job.status === 'idle') {
    return null
  }

  const outcome = outcomeOf(job)
  const troubled = job.status === 'rolled_back' || job.status === 'failed'

  return (
    <section
      className={`lein-box grid grid-cols-1 gap-3 p-5 ${troubled ? 'border-destructive' : ''}`}
      aria-label="Update"
    >
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className={`font-medium ${troubled ? 'text-destructive' : ''}`}>
          {outcome ?? `Updating to ${job.target_version}`}
        </h2>
        <span className="text-xs text-muted-foreground">
          {job.finished_at
            ? formatDateTime(job.finished_at)
            : job.started_at && `since ${formatDateTime(job.started_at)}`}
        </span>
      </div>
      <output className="text-sm break-words">
        {outcome ? (
          job.message !== outcome && job.message && `${job.message}.`
        ) : (
          <>
            {away
              ? 'The Ark is restarting. This goes on by itself once it answers again'
              : job.message}{' '}
            <span className="lein-loading text-muted-foreground" aria-hidden />
          </>
        )}
      </output>
      {job.log_tail && (
        // Open while something happens. Whoever closes it has it closed until the next page.
        <details open={!outcome}>
          <summary className="cursor-pointer text-sm text-muted-foreground focus-visible:outline-2 focus-visible:outline-neon">
            Log
          </summary>
          <pre className="lein-code mt-2 max-h-64 overflow-auto">{job.log_tail}</pre>
        </details>
      )}
    </section>
  )
}

type NotificationSettings = UpdateReport['notifications']

interface NotificationsProps {
  notifications: NotificationSettings
  mailConfigured: boolean
  onSaved: (notifications: NotificationSettings) => void
}

function Notifications({ notifications, mailConfigured, onSaved }: NotificationsProps) {
  const { busy, run } = useApi()
  const [message, setMessage] = useState<Message | null>(null)

  async function change(patch: Partial<NotificationSettings>) {
    if (busy) {
      return
    }

    setMessage(null)

    const outcome = await run(() =>
      createBrowserClient().PATCH('/api/v1/updates/settings', { body: patch }),
    )

    if (outcome?.ok) {
      onSaved(outcome.data)
    } else if (outcome) {
      setMessage({ kind: 'failed', text: outcome.message })
    }
  }

  return (
    <section className="lein-box grid grid-cols-1 gap-4 p-5">
      <h2 className="font-medium">Mail about updates</h2>
      {!mailConfigured && (
        <p className="text-sm text-muted-foreground">
          No mail server is set up yet. These apply once there is one, on the Mail tab.
        </p>
      )}
      <SwitchField
        label="Notify when a new release is available"
        hint="Once for each release."
        checked={notifications.email_notify_available}
        aria-disabled={busy}
        onChange={({ target }) => void change({ email_notify_available: target.checked })}
      />
      <SwitchField
        label="Notify when an update finishes or rolls back"
        hint="With what happened, and which version runs."
        checked={notifications.email_notify_result}
        aria-disabled={busy}
        onChange={({ target }) => void change({ email_notify_result: target.checked })}
      />
      <MessageNotice message={message} />
    </section>
  )
}
