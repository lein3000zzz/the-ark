import { useState } from 'react'

import type { ApiClient } from '~/api/client'
import { createBrowserClient } from '~/api/client'
import { useApi } from '~/lib/use-api'

type ApiRequest<T> = Promise<{ data?: T; error?: unknown; response: Response }>

/** For a button or a switch that does one thing, and says so when that did not work. */
export function useAct(onDone: () => void) {
  const { busy, run } = useApi()
  const [failure, setFailure] = useState<string | null>(null)

  async function act<T>(request: (client: ApiClient) => ApiRequest<T>) {
    const outcome = await run(() => request(createBrowserClient()))

    if (outcome) {
      setFailure(outcome.ok ? null : outcome.message)
    }

    // What is not there any more is gone from the list too.
    if (outcome?.ok || outcome?.status === 404) {
      onDone()
    }
  }

  return { busy, failure, act }
}
