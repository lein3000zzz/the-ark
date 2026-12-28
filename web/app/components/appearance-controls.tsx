import { Monitor, Moon, Sun, type LucideIcon } from 'lucide-react'

import { PALETTES, THEMES, type Palette, type Theme } from '~/lib/appearance'
import { useAppearance } from '~/lib/appearance-context'

import { AccentPicker } from './accent-picker'

const THEME_LABELS: Record<Theme, { label: string; icon: LucideIcon }> = {
  system: { label: 'System', icon: Monitor },
  light: { label: 'Light', icon: Sun },
  dark: { label: 'Dark', icon: Moon },
}

const PALETTE_LABELS: Record<Palette, string> = { stark: 'Stark', soft: 'Soft' }

export function AppearanceControls() {
  const { appearance, choose } = useAppearance()
  const { theme, palette } = appearance

  return (
    <div className="flex flex-wrap items-center gap-2">
      <div className="lein-choice" role="radiogroup" aria-label="Theme">
        {THEMES.map((value) => {
          const { label, icon: Icon } = THEME_LABELS[value]

          return (
            <label key={value} title={label}>
              <input
                type="radio"
                name="theme"
                value={value}
                aria-label={label}
                checked={theme === value}
                onChange={() => choose({ ...appearance, theme: value })}
              />
              <Icon size={14} aria-hidden />
            </label>
          )
        })}
      </div>
      <div className="lein-choice" role="radiogroup" aria-label="Palette">
        {PALETTES.map((value) => (
          <label key={value}>
            <input
              type="radio"
              name="palette"
              value={value}
              checked={palette === value}
              onChange={() => choose({ ...appearance, palette: value })}
            />
            {PALETTE_LABELS[value]}
          </label>
        ))}
      </div>
      <AccentPicker appearance={appearance} choose={choose} />
    </div>
  )
}
