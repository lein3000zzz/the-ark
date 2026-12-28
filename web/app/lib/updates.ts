import type { UpdateJobBody, UpdateReport } from '~/api/client'

export const UPDATES_PATH = '/settings?tab=updates'

/** Where a browser keeps which version its user does not want to be reminded of. */
export const DISMISSED_KEY = 'ark-update-dismissed'

/** What is shown of a report in one word. */
export type Standing = 'available' | 'current' | 'own-build' | 'unknown'

const RELEASE = /^\d+\.\d+\.\d+/

export function standingOf({ current_version, latest, update_available }: UpdateReport): Standing {
  if (!RELEASE.test(current_version)) {
    return 'own-build'
  }

  if (update_available) {
    return 'available'
  }

  return latest ? 'current' : 'unknown'
}

/** The version to remind of, unless there is none, it is dismissed, or it is being installed. */
export function bannerVersion(
  report: UpdateReport | null,
  dismissed: string | null,
): string | null {
  const version = report?.update_available ? report.latest?.version : undefined

  return version && version !== dismissed && report?.job.status !== 'running' ? version : null
}

/** Storage can be turned off, which throws. Then a version is dismissed until the next page. */
export function readDismissed(storage: () => Pick<Storage, 'getItem'>): string | null {
  try {
    return storage().getItem(DISMISSED_KEY)
  } catch {
    return null
  }
}

export function writeDismissed(storage: () => Pick<Storage, 'setItem'>, version: string) {
  try {
    storage().setItem(DISMISSED_KEY, version)
  } catch {
    // See above.
  }
}

type Outcome = Exclude<UpdateJobBody['status'], 'idle' | 'running'>

const OUTCOMES: Record<Outcome, (version: string) => string> = {
  succeeded: (version) => `Updated to ${version}`,
  rolled_back: (version) => `The update to ${version} was rolled back`,
  failed: (version) => `The update to ${version} failed`,
}

/** How the last update went, or null if there is none that has ended. */
export function outcomeOf({ status, target_version }: UpdateJobBody): string | null {
  return status === 'idle' || status === 'running' ? null : OUTCOMES[status](target_version)
}

/** What to run on the machine to update without the updater. */
export function manualCommands(version: string): string {
  const compose = 'docker compose -f deployments/docker-compose.yml --env-file .env --profile app'

  return [`# in .env: ARK_VERSION=${version}`, `${compose} pull`, `${compose} up -d`].join('\n')
}
