import { useEffect, useRef, type RefObject } from 'react'
import type uPlot from 'uplot'
import 'uplot/dist/uPlot.min.css'

/** The palette's colours as a canvas understands them. */
export interface ChartColors {
  line: string
  band: string
  grid: string
  text: string
  surface: string
}

const COLORS: Record<keyof ChartColors, string> = {
  line: 'var(--neon)',
  band: 'color-mix(in oklab, var(--neon) 16%, transparent)',
  grid: 'var(--border)',
  text: 'var(--muted-foreground)',
  surface: 'var(--card)',
}

/**
 * Asks the browser what the colours are at this place of the page. A canvas cannot read
 * variables, and the variables themselves only say how each palette mixes its colours.
 */
function readColors(host: HTMLElement): ChartColors {
  const probe = document.createElement('span')

  host.append(probe)

  const read = (color: string) => {
    probe.style.color = color

    return getComputedStyle(probe).color
  }
  const colors: ChartColors = {
    line: read(COLORS.line),
    band: read(COLORS.band),
    grid: read(COLORS.grid),
    text: read(COLORS.text),
    surface: read(COLORS.surface),
  }

  probe.remove()

  return colors
}

/**
 * Calls back when the theme, the palette or the accent changes. Once for each frame at most, as a
 * hue that is being chosen changes many times over.
 */
function watchAppearance(callBack: () => void): () => void {
  let frame = 0
  const onChange = () => {
    cancelAnimationFrame(frame)
    frame = requestAnimationFrame(callBack)
  }
  const observer = new MutationObserver(onChange)
  const system = window.matchMedia('(prefers-color-scheme: dark)')

  observer.observe(document.documentElement, {
    attributes: true,
    attributeFilter: ['class', 'style', 'data-theme', 'data-mode', 'data-palette'],
  })
  system.addEventListener('change', onChange)

  return () => {
    cancelAnimationFrame(frame)
    observer.disconnect()
    system.removeEventListener('change', onChange)
  }
}

type PlotOptions = Omit<uPlot.Options, 'width' | 'height'>

interface PlotParams {
  height: number
  data: uPlot.AlignedData
  /** Must stay the same function between renders, unless the chart has to be made anew. */
  options: (colors: ChartColors, plots: typeof uPlot) => PlotOptions
}

/**
 * Draws a chart into the element that gets the ref. The library is loaded in the browser only,
 * so on the server, and until then, the element is empty and has to have its height already.
 */
export function usePlot({ height, data, options }: PlotParams): {
  host: RefObject<HTMLDivElement | null>
  plot: RefObject<uPlot | null>
} {
  const host = useRef<HTMLDivElement>(null)
  const plot = useRef<uPlot | null>(null)
  const latest = useRef(data)

  useEffect(() => {
    latest.current = data
    plot.current?.setData(data)
  }, [data])

  useEffect(() => {
    const element = host.current
    if (!element) {
      return
    }

    let closed = false
    let stopWatching = () => {}
    const sizes = new ResizeObserver(() => {
      const width = element.clientWidth

      if (plot.current && width > 0 && width !== plot.current.width) {
        plot.current.setSize({ width, height })
      }
    })

    async function start(target: HTMLDivElement) {
      const { default: Plot } = await import('uplot')

      if (closed) {
        return
      }

      // Colours go into the canvas when it is drawn, so others need another drawing.
      const draw = () => {
        plot.current?.destroy()
        plot.current = new Plot(
          { ...options(readColors(target), Plot), width: target.clientWidth, height },
          latest.current,
          target,
        )
      }

      draw()
      stopWatching = watchAppearance(draw)
      sizes.observe(target)
    }

    void start(element)

    return () => {
      closed = true
      stopWatching()
      sizes.disconnect()
      plot.current?.destroy()
      plot.current = null
    }
  }, [height, options])

  return { host, plot }
}
