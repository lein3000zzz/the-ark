import { useState } from 'react'

import { attempt } from '~/api/attempt'
import { createBrowserClient } from '~/api/client'

export function useSignOut() {
  const [busy, setBusy] = useState(false)
  const [failure, setFailure] = useState<string | null>(null)

  async function signOut() {
    setBusy(true)
    setFailure(null)

    const outcome = await attempt(createBrowserClient().POST('/api/v1/auth/logout'))

    if (outcome.ok || outcome.status === 401) {
      // A new page rather than a navigation, so that nothing of this one stays in memory.
      window.location.assign('/login')

      return
    }

    setBusy(false)
    setFailure(outcome.message)
  }

  return { busy, failure, signOut }
}
