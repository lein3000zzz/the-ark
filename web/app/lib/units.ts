const UNITS = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']

/** An amount of data, in the units that Proxmox uses too. */
export function formatBytes(bytes: number): string {
  let value = Math.max(bytes, 0)
  let unit = 0

  while (value >= 1024 && unit < UNITS.length - 1) {
    value /= 1024
    unit += 1
  }

  // 1023.6 must not become 1024.
  const text = value < 10 && unit > 0 ? value.toFixed(1) : String(Math.floor(value))

  return `${text.replace(/\.0$/, '')} ${UNITS[unit]}`
}

export function formatPercent(percent: number): string {
  return `${percent < 10 ? Number(percent.toFixed(1)) : Math.round(percent)}%`
}

export const formatCount = (value: number): string => String(Number(value.toFixed(1)))

const SCALES = ['', 'k', 'M', 'G', 'T']

/** A number of any size in a few characters, such as 0.125, 42.5 or 1.2M. */
export function formatAmount(value: number): string {
  let scaled = value
  let scale = 0

  // What would be written as 1000 is 1k already, and 1000k is 1M.
  while (Math.abs(scaled) >= (scale === 0 ? 999.5 : 999.95) && scale < SCALES.length - 1) {
    scaled /= 1000
    scale += 1
  }

  return `${scale > 0 ? Number(scaled.toFixed(1)) : Number(scaled.toPrecision(3))}${SCALES[scale]}`
}

const FORMATS = new Map<string, (value: number) => string>()

/** Writes values in a unit that someone chose. It is the same function for the same unit. */
export function formatIn(unit: string): (value: number) => string {
  const known = FORMATS.get(unit)

  if (known) {
    return known
  }

  const format = formatOf(unit)

  FORMATS.set(unit, format)

  return format
}

function formatOf(unit: string): (value: number) => string {
  switch (unit.toLowerCase()) {
    case '':
      return formatAmount
    case '%':
    case 'percent':
      // Not rounded up to 100, which would hide an outage.
      return (value) =>
        value > 99.9 && value < 100
          ? `${Math.floor(value * 100) / 100}%`
          : `${formatAmount(value)}%`
    case 'b':
    case 'bytes':
      return (value) => (value < 0 ? `-${formatBytes(-value)}` : formatBytes(value))
    default:
      return (value) => `${formatAmount(value)} ${unit}`
  }
}

export const formatLoad = (value: number): string => value.toFixed(2)

/** The two largest parts of a time, such as 12 d 3 h. */
export function formatDuration(seconds: number): string {
  const minutes = Math.floor(seconds / 60)
  const hours = Math.floor(minutes / 60)
  const days = Math.floor(hours / 24)

  if (days > 0) {
    return `${days} d ${hours % 24} h`
  }

  if (hours > 0) {
    return `${hours} h ${minutes % 60} min`
  }

  return minutes > 0 ? `${minutes} min` : `${Math.floor(seconds)} s`
}

/** A part of a whole in percent, or 0 when there is no whole. */
export const share = (part: number, whole: number): number => (whole > 0 ? (part / whole) * 100 : 0)

export const plural = (count: number, one: string, many = `${one}s`): string =>
  `${count} ${count === 1 ? one : many}`

/** How long until a time, such as in 2 h 5 min, or null when it is over or nobody knows. */
export function formatUntil(at: string | null, now: number): string | null {
  const seconds = at ? (Date.parse(at) - now) / 1000 : 0

  return seconds > 0 ? `in ${formatDuration(seconds)}` : null
}

/** For how long something has been going on. */
export function formatSince(at: string | null, now: number): string | null {
  const start = at ? Date.parse(at) : Number.NaN

  // The clocks of two machines are never quite the same.
  return Number.isNaN(start) ? null : `for ${formatDuration(Math.max(now - start, 0) / 1000)}`
}
