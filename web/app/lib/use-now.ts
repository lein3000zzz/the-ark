import { useEffect, useState } from 'react'

const STEP_MS = 15 * 1000

/**
 * The time in milliseconds, for texts such as "in 5 min". It begins with a time that the server
 * and the browser both know, as they have to render the same.
 */
export function useNow(first: string): number {
  const [now, setNow] = useState(() => Date.parse(first))

  useEffect(() => {
    const update = () => setNow(Date.now())
    const timer = setInterval(update, STEP_MS)

    update()

    return () => clearInterval(timer)
  }, [])

  return now
}
