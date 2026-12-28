import { useCallback, useEffect, useRef, useState } from 'react'

import { attempt, type Outcome } from '~/api/attempt'
import {
  CONNECTOR_TIMEOUT_MS,
  createBrowserClient,
  type AlertPreview,
  type AlertRuleSettings,
} from '~/api/client'

/** How long the form has to stay as it is before it is looked at again. */
const PAUSE_MS = 600

interface LatestOptions<Q, A> {
  ask: (question: Q, signal: AbortSignal) => Promise<A>
  onAnswer: (answer: A) => void
}

/** Asks one question at a time. A newer one ends the one before, whose answer is never heard of. */
export function latestOnly<Q, A>({ ask, onAnswer }: LatestOptions<Q, A>) {
  let current: AbortController | null = null
  let timer: ReturnType<typeof setTimeout> | undefined

  function stop() {
    clearTimeout(timer)
    current?.abort()
    current = null
  }

  async function start(question: Q) {
    const mine = new AbortController()

    current = mine

    const answer = await ask(question, mine.signal)

    if (current === mine) {
      current = null
      onAnswer(answer)
    }
  }

  return {
    stop,
    /** Asks after a pause, in which another question may take the place of this one. */
    ask(question: Q, pause: number) {
      stop()

      if (pause === 0) {
        void start(question)
      } else {
        timer = setTimeout(() => void start(question), pause)
      }
    },
  }
}

const load = (body: AlertRuleSettings, signal: AbortSignal): Promise<Outcome<AlertPreview>> =>
  attempt(
    createBrowserClient().POST('/api/v1/alerts/rules/preview', {
      body,
      signal,
      // Going through a week takes a while, which nobody should spend on what was given up.
      fetch: (request) =>
        fetch(
          new Request(request, {
            signal: AbortSignal.any([request.signal, AbortSignal.timeout(CONNECTOR_TIMEOUT_MS)]),
          }),
        ),
    }),
  )

/** What changes nothing about when a rule fires is left out, so that it is not asked for again. */
export const previewBody = (rule: AlertRuleSettings): AlertRuleSettings => ({
  ...rule,
  name: 'Preview',
  enabled: true,
  channel_ids: [],
})

/**
 * What a rule would have done lately. It is asked for once, and from then on whenever the rule
 * becomes another one. Without a rule, there is nothing to ask for.
 */
export function useRulePreview(rule: AlertRuleSettings | null) {
  /** How many times it was asked for. */
  const [asked, setAsked] = useState(0)
  const [outcome, setOutcome] = useState<{ key: string; result: Outcome<AlertPreview> } | null>(
    null,
  )
  const first = useRef(true)
  const key = rule ? JSON.stringify(previewBody(rule)) : ''

  useEffect(() => {
    if (asked === 0 || !key) {
      return
    }

    const runner = latestOnly<string, { key: string; result: Outcome<AlertPreview> }>({
      ask: async (question, signal) => ({
        key: question,
        result: await load(JSON.parse(question) as AlertRuleSettings, signal),
      }),
      onAnswer: setOutcome,
    })

    runner.ask(key, first.current ? 0 : PAUSE_MS)
    first.current = false

    return runner.stop
  }, [asked, key])

  return {
    asked: asked > 0,
    // Half a rule has no preview, and that of the one before would be wrong.
    outcome: key ? (outcome?.result ?? null) : null,
    /** Whether what there is belongs to the rule as it was before. */
    busy: asked > 0 && key !== '' && outcome?.key !== key,
    ask: useCallback(() => {
      first.current = true
      setOutcome(null)
      setAsked((times) => times + 1)
    }, []),
  }
}
