import type { HealthView } from '~/lib/health'

const STATE_CLASSES: Record<HealthView['state'], string> = {
  ok: 'lein-chip-strong lein-chip-live',
  degraded: 'border-destructive text-destructive',
  unreachable: 'border-destructive text-destructive',
}

export function StatusChip({ health }: { health: HealthView }) {
  return <span className={`lein-chip ${STATE_CLASSES[health.state]}`}>{health.label}</span>
}
