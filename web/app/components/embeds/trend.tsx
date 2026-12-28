import { useMemo } from 'react'

import { Sparkline } from '~/components/charts/sparkline'

interface TrendProps {
  label: string
  times: number[]
  values: (number | null)[]
}

/** The last hour as a line, once there is enough of it for one. */
export function Trend({ label, times, values }: TrendProps) {
  const data = useMemo(() => ({ times, values }), [times, values])

  return (
    times.length > 1 &&
    values.some((value) => value !== null) && (
      <div className="grid gap-1">
        <span className="text-xs text-muted-foreground">{label}</span>
        <Sparkline data={data} label={label} />
      </div>
    )
  )
}
