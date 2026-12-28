import { useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { attempt, type Outcome } from '~/api/attempt'

import { loginPath } from './next'

type ApiRequest<T> = Promise<{ data?: T; error?: unknown; response: Response }>

/**
 * Runs one request at a time from a page of the dashboard. If the session has ended in the
 * meantime, it goes to the sign-in page, which comes back here.
 */
export function useApi() {
  const navigate = useNavigate()
  const location = useLocation()
  const [busy, setBusy] = useState(false)

  async function run<T>(request: () => ApiRequest<T>): Promise<Outcome<T> | null> {
    if (busy) {
      return null
    }

    setBusy(true)

    const outcome = await attempt(request())

    setBusy(false)

    if (!outcome.ok && outcome.status === 401) {
      void navigate(loginPath(location))

      return null
    }

    return outcome
  }

  return { busy, run }
}
