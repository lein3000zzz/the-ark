import { ArrowUpCircle, X } from 'lucide-react'
import { useCallback, useEffect, useState } from 'react'
import { Link, useLocation } from 'react-router'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type UpdateReport } from '~/api/client'
import { bannerVersion, readDismissed, UPDATES_PATH, writeDismissed } from '~/lib/updates'
import { useEvents } from '~/lib/use-events'

const storage = () => window.localStorage

/**
 * Says on every page that there is a new version, until that is dismissed. It is loaded once the
 * page is there, as nobody should wait for it.
 */
export function UpdateBanner() {
  const { pathname, search } = useLocation()
  const [report, setReport] = useState<UpdateReport | null>(null)
  const [dismissed, setDismissed] = useState<string | null>(null)

  const load = useCallback(async () => {
    const outcome = await attempt(createBrowserClient().GET('/api/v1/updates/status'))

    if (outcome.ok) {
      setDismissed(readDismissed(storage))
      setReport(outcome.data)
    }
  }, [])

  useEffect(() => {
    const timer = setTimeout(load)

    return () => clearTimeout(timer)
  }, [load])

  useEvents(({ name }) => {
    if (name === 'update.changed' || name === 'resync') {
      void load()
    }
  })

  const version = bannerVersion(report, dismissed)

  // The page that it leads to says the same.
  if (!version || pathname + search === UPDATES_PATH) {
    return null
  }

  return (
    <UpdateNotice
      version={version}
      onDismiss={() => {
        writeDismissed(storage, version)
        setDismissed(version)
      }}
    />
  )
}

export function UpdateNotice({ version, onDismiss }: { version: string; onDismiss: () => void }) {
  return (
    <aside
      aria-label="Update"
      className="mb-6 flex items-center justify-between gap-3 border border-border bg-card px-4 py-2 text-sm"
    >
      <p className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="flex items-center gap-2">
          <ArrowUpCircle size={14} className="shrink-0 text-neon" aria-hidden />
          Update available (v{version})
        </span>
        <Link
          to={UPDATES_PATH}
          className="underline underline-offset-4 focus-visible:outline-2 focus-visible:outline-neon"
        >
          See what is new
        </Link>
      </p>
      <button
        type="button"
        className="lein-button lein-button-quiet lein-button-small"
        aria-label={`Dismiss version ${version}`}
        onClick={onDismiss}
      >
        <X size={14} aria-hidden />
      </button>
    </aside>
  )
}
