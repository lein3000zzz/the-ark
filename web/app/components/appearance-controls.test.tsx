import { isValidElement, type ReactElement, type ReactNode } from 'react'
import { describe, expect, it, vi } from 'vitest'

import type { Appearance } from '~/lib/appearance'
import { AppearanceContext } from '~/lib/appearance-context'
import { renderPage } from '~/lib/render.fixture'

import { AccentPanel, HUES } from './accent-picker'
import { AppearanceControls } from './appearance-controls'

const controls = (appearance: Appearance) =>
  renderPage(
    <AppearanceContext value={{ appearance, choose: () => {} }}>
      <AppearanceControls />
    </AppearanceContext>,
  )

type Props = Record<string, any> & { children?: ReactNode }

/** Every element in what a component without state returns. */
function elementsOf(node: ReactNode): ReactElement<Props>[] {
  if (Array.isArray(node)) {
    return node.flatMap(elementsOf)
  }

  return isValidElement<Props>(node) ? [node, ...elementsOf(node.props.children)] : []
}

function panel(accent: number | null) {
  const choose = vi.fn()
  const appearance: Appearance = { theme: 'dark', palette: 'soft', accent }
  const elements = elementsOf(AccentPanel({ appearance, choose }))
  const button = (text: string) =>
    elements.find(({ type, props }) => type === 'button' && [props.children].flat().includes(text))
      ?.props

  return { choose, button, slider: elements.find(({ type }) => type === 'input')!.props }
}

const event = { currentTarget: { closest: () => null } }

describe('AppearanceControls', () => {
  it('shows what is chosen', () => {
    const html = controls({ theme: 'dark', palette: 'soft', accent: 210 })

    expect(html).toMatch(/aria-label="Dark"[^>]*checked=""/)
    expect(html).toContain('aria-label="Accent: 210°"')
    expect(html).toContain('>210°</output>')
    expect(html).toContain('Reset to default')
  })

  it('has the usual accent and nothing to reset until one is chosen', () => {
    const html = controls({ theme: 'system', palette: 'stark', accent: null })

    expect(html).toContain('aria-label="Accent: Default"')
    expect(html).toContain('>Default</output>')
    expect(html).not.toContain('Reset to default')
  })

  it('opens the picker from its button, without a script', () => {
    const html = controls({ theme: 'system', palette: 'stark', accent: null })
    const [, target] = /popoverTarget="([^"]+)"/i.exec(html)!

    expect(html).toMatch(new RegExp(`<fieldset id="${target}" popover="auto"`))
  })
})

describe('AccentPanel', () => {
  it('offers a hue of every colour, each once', () => {
    const hues = HUES.map(({ hue }) => hue)

    expect(hues[0]).toBeNull()
    expect(new Set(hues).size).toBe(hues.length)
    expect(hues.slice(1).every((hue) => hue !== null && hue >= 0 && hue <= 360)).toBe(true)
  })

  it('takes a preset, and leaves the theme and the palette alone', () => {
    const { choose, button } = panel(null)

    expect(button('Default')!['aria-pressed']).toBe(true)
    button('Violet')!.onClick(event)
    expect(choose).toHaveBeenCalledExactlyOnceWith({ theme: 'dark', palette: 'soft', accent: 290 })
  })

  it('takes every hue from the slider', () => {
    const { choose, slider } = panel(210)

    expect(slider).toMatchObject({ type: 'range', min: 0, max: 360, step: 1, value: 210 })
    slider.onChange({ target: { valueAsNumber: 0 } })
    expect(choose).toHaveBeenCalledExactlyOnceWith({ theme: 'dark', palette: 'soft', accent: 0 })
  })

  it('goes back to the usual one', () => {
    const { choose, button } = panel(0)

    button('Reset to default')!.onClick(event)
    expect(choose).toHaveBeenCalledExactlyOnceWith({ theme: 'dark', palette: 'soft', accent: null })
    expect(panel(null).button('Reset to default')).toBeUndefined()
  })
})
