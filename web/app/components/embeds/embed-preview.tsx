import { Check, Copy } from 'lucide-react'
import { useEffect, useId, useState } from 'react'

import type { EmbedBody } from '~/api/client'
import { Choice } from '~/components/choice'
import { SwitchField } from '~/components/form-switch'
import type { Palette, Theme } from '~/lib/appearance'
import { copyText } from '~/lib/clipboard'
import type { EmbedOptions } from '~/lib/embed'
import { badgeAddress, embedAddress, heightOf, snippetsOf } from '~/lib/embeds'

const USUAL: EmbedOptions = { theme: 'system', palette: 'stark', accent: null, transparent: false }
const USUAL_HUE = 195
const SHOWN_MS = 2000

const THEMES: { id: Theme; label: string }[] = [
  { id: 'system', label: 'Auto' },
  { id: 'light', label: 'Light' },
  { id: 'dark', label: 'Dark' },
]

const PALETTES: { id: Palette; label: string }[] = [
  { id: 'stark', label: 'Stark' },
  { id: 'soft', label: 'Soft' },
]

interface EmbedPreviewProps {
  embed: EmbedBody
  /** The origin that other pages reach The Ark at. */
  base: string
}

/** An embed and its badge as other pages show them, and the texts that put them there. */
export function EmbedPreview({ embed, base }: EmbedPreviewProps) {
  const id = useId()
  const [look, setLook] = useState(USUAL)
  const snippets = snippetsOf(embed, base, look)
  // From this very site, whichever address it was opened at. The frame waits until the slider
  // rests, as each address is another page to load.
  const page = embedAddress('', embed.token, useSettled(look))
  const badge = badgeAddress('', embed.token, look)

  return (
    <section
      className="lein-box grid grid-cols-[minmax(0,1fr)] gap-5 p-5"
      aria-labelledby={`${id}-title`}
    >
      <h2 id={`${id}-title`} className="font-medium">
        Preview of {embed.title}
      </h2>
      <div className="flex flex-wrap items-end gap-x-6 gap-y-3">
        <Choice
          label="Theme"
          options={THEMES}
          selected={look.theme}
          onSelect={(theme) => setLook({ ...look, theme })}
        />
        <Choice
          label="Palette"
          options={PALETTES}
          selected={look.palette}
          onSelect={(palette) => setLook({ ...look, palette })}
        />
        <div className="flex items-center gap-2 text-sm">
          <label htmlFor={`${id}-hue`}>Accent</label>
          <input
            id={`${id}-hue`}
            type="range"
            min={0}
            max={360}
            value={look.accent ?? USUAL_HUE}
            className="w-32 accent-(--neon)"
            onChange={({ currentTarget }) =>
              setLook({ ...look, accent: Number(currentTarget.value) })
            }
          />
          <span className="w-8 text-xs text-muted-foreground tabular-nums">
            {look.accent ?? USUAL_HUE}
          </span>
        </div>
        <SwitchField
          label="Transparent"
          checked={look.transparent}
          onChange={({ currentTarget }) => setLook({ ...look, transparent: currentTarget.checked })}
        />
      </div>

      {embed.enabled ? (
        <div className="grid items-start gap-5 lg:grid-cols-[minmax(0,3fr)_minmax(0,2fr)]">
          <figure className="grid gap-2">
            <figcaption className="text-xs text-muted-foreground">Widget</figcaption>
            {/* A page of this very site, which a sandbox could not hold unless it took its updates away. */}
            {/* oxlint-disable-next-line react/iframe-missing-sandbox */}
            <iframe
              // Another document rather than another step in the history of this page.
              key={page}
              src={page}
              title={embed.title}
              className="w-full max-w-md"
              style={{ height: heightOf(embed), border: 0 }}
            />
          </figure>
          <figure className="grid gap-2">
            <figcaption className="text-xs text-muted-foreground">Badge</figcaption>
            <Badge
              // Browsers keep a badge for half a minute, so a change needs another address.
              address={`${badge}${badge.includes('?') ? '&' : '?'}v=${Date.parse(embed.updated_at)}`}
              title={embed.title}
            />
            <p className="text-xs text-muted-foreground">
              A badge has a theme and a palette, but no accent, and is up to 30 seconds old.
            </p>
          </figure>
        </div>
      ) : (
        <div className="lein-notice">
          <b>This embed is turned off</b>
          There is nothing at its addresses until it is turned on again.
        </div>
      )}

      {look.transparent && look.theme === 'system' && (
        <p className="text-xs text-muted-foreground">
          Browsers fill in the background of a frame whose theme is not that of the page around it.
          Choose the theme of that page.
        </p>
      )}

      <dl className="grid grid-cols-[minmax(0,1fr)] gap-4">
        <Snippet label="Frame, as HTML" text={snippets.iframe} />
        <Snippet label="Address of the widget" text={snippets.page} />
        <Snippet label="Badge, as Markdown" text={snippets.markdown} />
        <Snippet label="Badge, as HTML" text={snippets.image} />
      </dl>
    </section>
  )
}

const SETTLE_MS = 300

/** What a value was when it last stayed the same for a moment. */
function useSettled<T>(value: T): T {
  const [settled, setSettled] = useState(value)

  useEffect(() => {
    const timer = setTimeout(() => setSettled(value), SETTLE_MS)

    return () => clearTimeout(timer)
  }, [value])

  return settled
}

const REFRESH_MS = 30_000

function Badge({ address, title }: { address: string; title: string }) {
  const [round, setRound] = useState(0)

  useEffect(() => {
    const timer = setInterval(() => setRound((current) => current + 1), REFRESH_MS)

    return () => clearInterval(timer)
  }, [])

  return (
    <img
      src={`${address}${round > 0 ? `.${round}` : ''}`}
      alt={`Badge of ${title}`}
      className="h-6 justify-self-start"
    />
  )
}

function Snippet({ label, text }: { label: string; text: string }) {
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
    <div className="grid grid-cols-[minmax(0,1fr)] gap-1.5">
      <dt className="flex items-center justify-between gap-3 text-sm">
        {label}
        <span className="flex items-center gap-2">
          <output className="text-xs text-muted-foreground">
            {result === 'copied' && 'Copied'}
            {result === 'failed' && 'Not copied'}
          </output>
          <button
            type="button"
            className="lein-button lein-button-small"
            aria-label={`Copy: ${label}`}
            onClick={async () => setResult((await copyText(text)) ? 'copied' : 'failed')}
          >
            <Icon size={13} aria-hidden />
            Copy
          </button>
        </span>
      </dt>
      <dd>
        <pre className="lein-code break-all whitespace-pre-wrap!">{text}</pre>
      </dd>
    </div>
  )
}
