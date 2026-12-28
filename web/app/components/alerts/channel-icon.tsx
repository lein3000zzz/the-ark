import { Bell, Mail, Send, Webhook, type LucideIcon } from 'lucide-react'

const ICONS: Record<string, LucideIcon> = { email: Mail, telegram: Send, webhook: Webhook }

export function ChannelIcon({ kind, size = 16 }: { kind: string; size?: number }) {
  const Icon = Object.hasOwn(ICONS, kind) ? ICONS[kind]! : Bell

  return <Icon size={size} className="shrink-0" aria-hidden />
}
