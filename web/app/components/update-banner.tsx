import { ArrowUpCircle, X } from 'lucide-react'
import { useState } from 'react'
import { Link, useLocation } from 'react-router'

import { bannerVersion, readDismissed, UPDATES_PATH, writeDismissed } from '~/lib/updates'
import { useUpdateReport } from '~/lib/use-update-report'

const storage = () => window.localStorage

/** Says on every page that there is a new version, until that is dismissed. */
export function UpdateBanner() {
  const { pathname, search } = useLocation()
  const report = useUpdateReport()
  const [dismissed, setDismissed] = useState<string | null>(null)
  // There is a report only in the browser, and it is there that the storage can be read.
  // It may have been dismissed in another tab since. Here it stays so without a storage, too.
  const version =
    bannerVersion(report, dismissed) && bannerVersion(report, report && readDismissed(storage))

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
