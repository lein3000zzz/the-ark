import { Copy, Download } from 'lucide-react'
import { useState } from 'react'

import { recoveryCodesFile } from '~/lib/recovery-codes'

/** New recovery codes, which cannot be shown again. */
export function RecoveryCodes({ codes }: { codes: string[] }) {
  const [copied, setCopied] = useState<'yes' | 'no' | null>(null)

  async function copy() {
    try {
      // Not there on a page without HTTPS.
      await navigator.clipboard.writeText(codes.join('\n'))
      setCopied('yes')
    } catch {
      setCopied('no')
    }
  }

  function download() {
    const url = URL.createObjectURL(new Blob([recoveryCodesFile(codes)], { type: 'text/plain' }))
    const link = document.createElement('a')
    link.href = url
    link.download = 'the-ark-recovery-codes.txt'
    link.click()
    URL.revokeObjectURL(url)
  }

  return (
    <div className="grid gap-4">
      <output className="lein-notice">
        <b>Save these recovery codes now</b>
        They are not shown again. Each one works once, in place of the code from the mail.
      </output>
      <ul className="lein-code grid grid-cols-2 gap-2 text-center text-base">
        {codes.map((code) => (
          <li key={code} className="border border-border py-1.5">
            {code}
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap items-center gap-2">
        <button type="button" className="lein-button" onClick={() => void copy()}>
          <Copy size={14} aria-hidden />
          Copy all
        </button>
        <button type="button" className="lein-button" onClick={download}>
          <Download size={14} aria-hidden />
          Download .txt
        </button>
        <output className="text-sm text-muted-foreground">
          {copied === 'yes' && 'Copied.'}
          {copied === 'no' && 'The browser did not allow copying. Download them instead.'}
        </output>
      </div>
    </div>
  )
}
