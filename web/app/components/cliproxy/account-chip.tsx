import type { CLIProxyAccount } from '~/lib/cliproxy'

const STATES: Record<CLIProxyAccount['status'], { label: string; look: string }> = {
  active: { label: 'Active', look: 'lein-chip-strong lein-chip-live' },
  cooldown: { label: 'Cooling down', look: 'border-dashed border-destructive text-destructive' },
  error: { label: 'Error', look: 'border-destructive text-destructive' },
  disabled: { label: 'Disabled', look: '' },
}

export function AccountChip({ status }: { status: CLIProxyAccount['status'] }) {
  const { label, look } = STATES[status]

  return <span className={`lein-chip shrink-0 ${look}`}>{label}</span>
}
