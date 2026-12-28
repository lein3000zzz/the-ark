import {
  Activity,
  AppWindow,
  Bell,
  ChartLine,
  Cloud,
  Cpu,
  Database,
  Globe,
  HardDrive,
  House,
  Network,
  Plug,
  Router,
  Server,
  Shield,
  Terminal,
  type LucideIcon,
} from 'lucide-react'

/** The icons that a plugin can name. It cannot bring any, as they would be somebody else's markup. */
const ICONS: Record<string, LucideIcon> = {
  activity: Activity,
  'app-window': AppWindow,
  bell: Bell,
  'chart-line': ChartLine,
  cloud: Cloud,
  cpu: Cpu,
  database: Database,
  globe: Globe,
  'hard-drive': HardDrive,
  house: House,
  network: Network,
  router: Router,
  server: Server,
  shield: Shield,
  terminal: Terminal,
}

export function PluginIcon({ name, size = 16 }: { name: string; size?: number }) {
  const Icon = Object.hasOwn(ICONS, name) ? ICONS[name]! : Plug

  return <Icon size={size} aria-hidden />
}
