import { ExternalLink as Icon } from 'lucide-react'
import type { ReactNode } from 'react'

import { webAddress } from '~/lib/links'

/** A link to another site, in a tab of its own, or only the text if the address is not one. */
export function ExternalLink({ to, children }: { to: string; children: ReactNode }) {
  const address = webAddress(to)

  return address ? (
    <a
      href={address}
      target="_blank"
      rel="noopener noreferrer"
      className="inline-flex items-center gap-1.5 underline-offset-4 hover:underline focus-visible:outline-2 focus-visible:outline-neon"
    >
      {children}
      <Icon size={12} className="shrink-0" aria-hidden />
    </a>
  ) : (
    <>{children}</>
  )
}
