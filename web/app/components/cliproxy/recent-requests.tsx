import type { CLIProxyAccount } from '~/lib/cliproxy'
import { formatAmount, plural } from '~/lib/units'

const WIDTH = 6
const GAP = 2
const HEIGHT = 22

/** The requests of the last hour, one bar for every ten minutes, and how many there were. */
export function RecentRequests({ buckets }: { buckets: CLIProxyAccount['recent_requests'] }) {
  const requests = buckets.reduce((sum, { success, failed }) => sum + success + failed, 0)
  const failures = buckets.reduce((sum, { failed }) => sum + failed, 0)

  if (requests === 0) {
    return <span className="text-muted-foreground">–</span>
  }

  const most = Math.max(...buckets.map(({ success, failed }) => success + failed))
  const scale = (value: number) => (value > 0 ? Math.max((value / most) * HEIGHT, 1.5) : 0)

  return (
    <span className="grid gap-0.5">
      <svg
        width={buckets.length * (WIDTH + GAP) - GAP}
        height={HEIGHT}
        role="img"
        aria-label={`${plural(requests, 'request')} in the last hour, ${failures} failed`}
      >
        {buckets.map(({ success, failed }, index) => {
          const bad = scale(failed)
          const good = Math.min(scale(success), HEIGHT - bad)
          const x = index * (WIDTH + GAP)
          const ago = (buckets.length - 1 - index) * 10

          return (
            // The place is what tells one from another.
            // oxlint-disable-next-line react/no-array-index-key
            <g key={index}>
              <title>
                {`${ago === 0 ? 'Now' : `${ago} min ago`}: ${plural(success + failed, 'request')}, ${failed} failed`}
              </title>
              {/* All of its height can be pointed at, and the line stays where nothing happened. */}
              <rect x={x} width={WIDTH + GAP} height={HEIGHT} fill="transparent" />
              <rect x={x} y={HEIGHT - 1} width={WIDTH} height={1} fill="var(--border)" />
              <rect
                x={x}
                y={HEIGHT - good}
                width={WIDTH}
                height={good}
                fill="var(--muted-foreground)"
              />
              <rect
                x={x}
                y={HEIGHT - good - bad}
                width={WIDTH}
                height={bad}
                fill="var(--destructive)"
              />
            </g>
          )
        })}
      </svg>
      <span className="text-xs whitespace-nowrap text-muted-foreground">
        {formatAmount(requests)}
        {failures > 0 && `, ${formatAmount(failures)} failed`}
      </span>
    </span>
  )
}
