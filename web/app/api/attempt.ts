/** How a request went. A failure has a text for the person who made it. */
export type Outcome<T> =
  | { ok: true; data: T }
  | {
      ok: false
      /** 0 when there was no answer. */
      status: number
      message: string
    }

interface Problem {
  detail?: string
  errors?: { message?: string; location?: string }[] | null
}

const UNREACHABLE = 'The API does not answer. Try again.'

/** Waits for a request of the API client and never throws. */
export async function attempt<T>(
  request: Promise<{ data?: T; error?: unknown; response: Response }>,
): Promise<Outcome<T>> {
  try {
    const { data, error, response } = await request

    if (response.ok) {
      return { ok: true, data: data as T }
    }

    return { ok: false, status: response.status, message: explain(error, response) }
  } catch {
    return { ok: false, status: 0, message: UNREACHABLE }
  }
}

function explain(error: unknown, response: Response): string {
  // A proxy in between answers with a page of its own, which is not for showing.
  const problem: Problem = typeof error === 'object' && error !== null ? error : {}
  const details = (problem.errors ?? [])
    .map(({ location, message }) => [location?.replace(/^body\.?/, ''), message])
    .map((parts) => parts.filter(Boolean).join(': '))
    .filter(Boolean)
  const message = details.length > 0 ? `${details.join('; ')}.` : problem.detail

  if (response.status === 429) {
    return `Too many attempts. ${waitFor(response.headers.get('Retry-After'))}`
  }

  return message ?? (response.status >= 500 ? UNREACHABLE : 'That did not work. Try again.')
}

function waitFor(retryAfter: string | null): string {
  const seconds = Number(retryAfter)
  if (!retryAfter || !Number.isFinite(seconds) || seconds <= 0) {
    return 'Try again later.'
  }

  const minutes = Math.ceil(seconds / 60)

  return seconds < 60
    ? 'Try again in a minute.'
    : `Try again in ${minutes} minute${minutes === 1 ? '' : 's'}.`
}
