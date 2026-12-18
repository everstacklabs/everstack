import {
  Activity, Bell, Bot, Box, Bug, ChartGantt, ChartNoAxesCombined, Clock, Database, Flag, FolderOpen,
  Globe, History, KeyRound, Layers, LayoutGrid, Plug, Rocket, ScrollText, Settings, ShieldCheck, Sparkles,
  SquareFunction, type LucideIcon,
} from 'lucide-react'
import type { HostingInfo } from './hosting-scope'
import type { Product } from './products'

export type Picker = 'deployments' | 'variables' | 'jobs' | 'domains' | 'stores' | 'machines'
type Destination = {
  label: string
  href: string
  Icon: LucideIcon
  picker?: Picker
  /** A project page outside the pickers, opened for the current project. */
  page?: 'usage'
  count?: number
  disabled?: string
  instance?: boolean
  action?: () => void
}

const sandboxes = '/deployments/sandboxes'
const soon = (label: string, Icon: LucideIcon): Destination => ({ label, Icon, href: '', disabled: 'Coming soon' })

// Pending projects get the same rows without any actions. Shortcuts
// to instance tools keep their original product access and destinations.
export function hostingGroups(products: Product[], info?: HostingInfo) {
  if (!info?.project && !info?.pendingProject) return []
  const allowed = new Set(products.flatMap((product) => product.pages
    .filter((page) => !page.badge).map((page) => page.href)))
  const groups: Array<{ name: string; links: Destination[] }> = [
    { name: '', links: [
      { label: 'Overview', href: '/hosting', Icon: LayoutGrid },
      { label: 'Deployments', href: sandboxes, Icon: Rocket, picker: 'deployments', count: info.deployments.length },
      soon('Environments', Layers),
      { label: 'Variables', href: sandboxes, Icon: KeyRound, picker: 'variables' },
    ] },
    { name: 'Run', links: [
      { label: 'Databases', href: sandboxes, Icon: Database, picker: 'stores' },
      { label: 'Storage', href: '/storage/overview', Icon: FolderOpen },
      { label: 'Functions', href: '/deployments/functions', Icon: SquareFunction },
      { label: 'Jobs', href: sandboxes, Icon: Clock, picker: 'jobs' },
      { label: 'Sandboxes', href: sandboxes, Icon: Box, picker: 'machines' },
      soon('Flags', Flag),
    ] },
    { name: 'Watch', links: [
      { label: 'Logs', href: '/observability/logs', Icon: ScrollText },
      { label: 'Traces', href: '/observability/traces', Icon: ChartGantt },
      soon('Traffic', Activity),
      { label: 'Issues', href: '/observability/issues', Icon: Bug },
      { label: 'Alerts', href: '/observability/alerts', Icon: Bell },
    ] },
    { name: 'AI', links: [
      { label: 'Agents', href: '/deployments/agents', Icon: Bot },
      { label: 'Models', href: '/vault/llm-providers', Icon: Sparkles },
    ] },
    { name: 'Network', links: [
      { label: 'Domains', href: sandboxes, Icon: Globe, picker: 'domains', count: info.domains.length },
      soon('Firewall', ShieldCheck),
    ] },
    { name: 'Project', links: [
      { label: 'Integrations', href: '/settings/integrations', Icon: Plug },
      info.usage ? { label: 'Usage', href: '', Icon: ChartNoAxesCombined, page: 'usage' } : soon('Usage', ChartNoAxesCombined),
      { label: 'Activity', href: '/settings/events', Icon: History },
      { label: 'Settings', href: '', Icon: Settings, action: info.settings, disabled: info.settings ? undefined : 'Read only' },
    ] },
  ]
  return groups.map(({ name, links }) => ({
    name,
    links: links.filter(({ href }) => !href || allowed.has(href)).map((link) => {
      if (info.pendingProject) return { ...link, disabled: link.disabled === 'Coming soon' ? link.disabled : undefined }
      if (!link.href || link.href === '/hosting') return link
      if (!link.picker) return { ...link, instance: true }
      // An empty picker must never fall through to all instance resources.
      return { ...link, disabled: info[link.picker]?.length ? undefined : 'None' }
    }),
  })).filter((group) => group.links.length)
}
