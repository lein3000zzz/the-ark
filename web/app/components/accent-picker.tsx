import { RotateCcw } from 'lucide-react'
import { useId, type CSSProperties } from 'react'

import { DEFAULT_HUE, MAX_HUE, type Appearance, type Palette } from '~/lib/appearance'

/** Hues as the palettes mix them, so 45 is an orange here and not a yellow. */
export const HUES: readonly { label: string; hue: number | null }[] = [
  { label: 'Default', hue: null },
  { label: 'Blue', hue: 250 },
  { label: 'Violet', hue: 290 },
  { label: 'Pink', hue: 340 },
  { label: 'Red', hue: 20 },
  { label: 'Orange', hue: 50 },
  { label: 'Amber', hue: 80 },
  { label: 'Green', hue: 145 },
  { label: 'Teal', hue: 175 },
]

const nameOf = (hue: number | null) => (hue === null ? 'Default' : `${hue}°`)

interface AccentProps {
  appearance: Appearance
  choose: (appearance: Appearance) => void
}

/** The accent's hue: a few to pick from, and a slider for all the others. */
export function AccentPicker(props: AccentProps) {
  const id = useId()
  const name = nameOf(props.appearance.accent)

  return (
    <>
      <button
        type="button"
        className="lein-button lein-button-small"
        popoverTarget={id}
        aria-label={`Accent: ${name}`}
        title={`Accent: ${name}`}
      >
        <span className="swatch" aria-hidden />
        <span className="max-md:hidden" aria-hidden>
          Accent
        </span>
      </button>
      <fieldset
        id={id}
        popover="auto"
        className="popover w-76 max-w-[calc(100vw-1rem)]"
        aria-label="Accent"
      >
        <AccentPanel {...props} />
      </fieldset>
    </>
  )
}

/** What the picker opens. Everything shows at once, on the whole page. */
export function AccentPanel({ appearance, choose }: AccentProps) {
  const { accent, palette } = appearance
  const pick = (hue: number | null) => choose({ ...appearance, accent: hue })

  return (
    <div className="grid gap-4 text-sm">
      <fieldset className="grid min-w-0 grid-cols-3 gap-1.5" aria-label="Presets">
        {HUES.map(({ label, hue }) => (
          <button
            key={label}
            type="button"
            className="flex items-center gap-2 rounded-(--radius) border border-transparent px-2.5 py-1.5 text-xs hover:bg-foreground/8 focus-visible:outline-2 focus-visible:outline-neon aria-pressed:border-neon"
            aria-pressed={accent === hue}
            onClick={() => pick(hue)}
          >
            <Swatch hue={hue ?? DEFAULT_HUE} palette={palette} />
            {label}
          </button>
        ))}
      </fieldset>
      <label className="grid gap-1.5">
        <span className="flex justify-between">
          Hue
          <output className="text-muted-foreground tabular-nums">{nameOf(accent)}</output>
        </span>
        <input
          type="range"
          className="hue-slider"
          min={0}
          max={MAX_HUE}
          step={1}
          value={accent ?? DEFAULT_HUE}
          aria-valuetext={nameOf(accent)}
          onChange={(event) => pick(event.target.valueAsNumber)}
        />
      </label>
      {accent !== null && (
        <button
          type="button"
          className="lein-button lein-button-small justify-self-start"
          onClick={(event) => {
            // The button goes away, and must not take the focus with it.
            event.currentTarget.closest('fieldset')?.querySelector('input')?.focus()
            pick(null)
          }}
        >
          <RotateCcw size={13} aria-hidden />
          Reset to default
        </button>
      )}
    </div>
  )
}

/** The palette is named once more, as it mixes the accent anew wherever it is named. */
function Swatch({ hue, palette }: { hue: number; palette: Palette }) {
  return (
    <span
      className="swatch"
      data-palette={palette}
      style={{ '--accent-h': hue } as CSSProperties}
      aria-hidden
    />
  )
}
