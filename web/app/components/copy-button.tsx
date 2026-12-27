import { Check, Copy } from 'lucide-react'
import { useEffect, useState } from 'react'

import { copyText } from '~/lib/clipboard'

const SHOWN_MS = 2000

/** A short text that a click copies. */
export function CopyButton({ text }: { text: string }) {
  const [result, setResult] = useState<'copied' | 'failed' | null>(null)

  useEffect(() => {
    if (!result) {
      return
    }

    const timer = setTimeout(() => setResult(null), SHOWN_MS)

    return () => clearTimeout(timer)
  }, [result])

  const Icon = result === 'copied' ? Check : Copy

  return (
    <button
      type="button"
      className="inline-flex cursor-pointer items-center gap-1.5 text-left hover:text-neon focus-visible:outline-2 focus-visible:outline-neon"
      aria-label={`Copy ${text}`}
      onClick={async () => setResult((await copyText(text)) ? 'copied' : 'failed')}
    >
      <code className="lein-code">{text}</code>
      <Icon size={12} className="shrink-0" aria-hidden />
      <output className="text-xs">
        {result === 'copied' && <span className="sr-only">Copied</span>}
        {result === 'failed' && 'Not copied'}
      </output>
    </button>
  )
}
