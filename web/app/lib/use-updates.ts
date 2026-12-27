import { useCallback, useEffect, useRef, useState } from 'react'
import { useLocation, useNavigate } from 'react-router'

import { attempt } from '~/api/attempt'
import { createBrowserClient, type UpdateReport } from '~/api/client'

import { loginPath } from './next'
import { useEvents } from './use-events'

const POLL_MS = 2000

/**
 * What is known of updates, kept up to date. While an update runs it is asked for again and
 * again, also when nobody answers: the API is replaced along with the rest, and it is the new
 * one that answers in the end.
 */
export function useUpdates(loaded: UpdateReport | null) {
  const navigate = useNavigate()
  const location = useLocation()
  const [report, setReport] = useState(loaded)
  const [seen, setSeen] = useState(loaded)
  const [away, setAway] = useState(false)
  // The number of the last request, as an older answer must not replace a newer one.
  const latest = useRef(0)

  // What the loader brings later, on a navigation, is newer.
  if (seen !== loaded) {
    setSeen(loaded)
    setReport(loaded)
  }

  const show = useCallback((next: UpdateReport) => {
    latest.current += 1
    setReport(next)
    setAway(false)
  }, [])

  const merge = useCallback((part: Partial<UpdateReport>) => {
    setReport((now) => now && { ...now, ...part })
  }, [])

  const refresh = useCallback(async () => {
    latest.current += 1

    const own = latest.current
    const outcome = await attempt(createBrowserClient().GET('/api/v1/updates/status'))

    if (own !== latest.current) {
      return
    }

    if (outcome.ok) {
      show(outcome.data)
    } else if (outcome.status === 401) {
      void navigate(loginPath(location))
    } else {
      setAway(true)
    }
  }, [location, navigate, show])

  useEvents(({ name }) => {
    if (name === 'update.changed' || name === 'resync') {
      void refresh()
    }
  })

  // Another tab opens with what the loader brought when the page was opened.
  const first = useRef(refresh)

  useEffect(() => {
    const timer = setTimeout(first.current)

    return () => clearTimeout(timer)
  }, [])

  const running = report?.job.status === 'running'

  useEffect(() => {
    if (!running) {
      return
    }

    let timer: ReturnType<typeof setTimeout>
    let ended = false

    // One after the other, however long an answer takes.
    async function poll() {
      await refresh()

      if (!ended) {
        timer = setTimeout(poll, POLL_MS)
      }
    }

    timer = setTimeout(poll, POLL_MS)

    return () => {
      ended = true
      clearTimeout(timer)
    }
  }, [running, refresh])

  return {
    report,
    /** Whether the API did not answer the last time. */
    away,
    /** Puts a whole new report in place. */
    show,
    /** Changes a part of it, whatever else has come in since. */
    merge,
    refresh,
  }
}
