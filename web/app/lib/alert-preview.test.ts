import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { latestOnly, previewBody } from './alert-preview'
import { ruleOf } from './alert-rules.fixture'
import { settingsOfRule } from './alerts'

/** Answers a question once it is told to. */
function setUp() {
  const asked: { question: string; signal: AbortSignal; answer: () => void }[] = []
  const answers: string[] = []
  const runner = latestOnly<string, string>({
    ask: (question, signal) =>
      new Promise((resolve) => {
        asked.push({ question, signal, answer: () => resolve(`${question}!`) })
      }),
    onAnswer: (answer) => answers.push(answer),
  })

  return { asked, answers, runner }
}

describe('latestOnly', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('asks once for several changes in a row', async () => {
    const { asked, answers, runner } = setUp()

    runner.ask('a', 100)
    vi.advanceTimersByTime(50)
    runner.ask('b', 100)
    vi.advanceTimersByTime(99)
    expect(asked).toHaveLength(0)

    vi.advanceTimersByTime(1)
    expect(asked.map(({ question }) => question)).toEqual(['b'])

    asked[0]!.answer()
    await vi.runAllTimersAsync()
    expect(answers).toEqual(['b!'])
  })

  it('drops an older answer, whenever it comes', async () => {
    const { asked, answers, runner } = setUp()

    runner.ask('a', 0)
    runner.ask('b', 0)
    expect(asked[0]!.signal.aborted).toBe(true)

    asked[1]!.answer()
    asked[0]!.answer()
    await vi.runAllTimersAsync()
    expect(answers).toEqual(['b!'])
  })

  it('says nothing once it is stopped', async () => {
    const { asked, answers, runner } = setUp()

    runner.ask('a', 0)
    runner.stop()
    asked[0]!.answer()
    runner.ask('b', 100)
    runner.stop()
    await vi.runAllTimersAsync()

    expect(asked).toHaveLength(1)
    expect(answers).toEqual([])
  })
})

describe('previewBody', () => {
  it('is the same for rules that fire at the same times', () => {
    const rule = settingsOfRule(ruleOf())

    expect(previewBody({ ...rule, name: 'Other', enabled: false, channel_ids: ['ch1'] })).toEqual(
      previewBody(rule),
    )
    expect(previewBody({ ...rule, config: { fire_value: 1 } })).not.toEqual(previewBody(rule))
  })
})
