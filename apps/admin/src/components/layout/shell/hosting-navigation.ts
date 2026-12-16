import {
  Activity, Bell, Bot, Box, Braces, ChartGantt, ChartNoAxesCombined, Clock, createLucideIcon, Database, Flag, FolderOpen,
  Globe, History, KeyRound, Layers, LayoutGrid, Plug, Rocket, ScrollText, Settings, ShieldCheck, Sparkles, type LucideIcon,
} from 'lucide-react'
import type { HostingInfo } from './hosting-scope'
import type { Product } from './products'

// The console's Lucide release predates the updated Bug artwork.
const Bug = createLucideIcon('Bug', [
  ['path', { d: 'M12 20v-9', key: 'body' }],
  ['path', { d: 'M14 7a4 4 0 0 1 4 4v3a6 6 0 0 1-12 0v-3a4 4 0 0 1 4-4z', key: 'shell' }],
  ['path', { d: 'M14.12 3.88 16 2', key: 'right' }],
  ['path', { d: 'M21 21a4 4 0 0 0-3.81-4', key: 'r1' }],
  ['path', { d: 'M21 5a4 4 0 0 1-3.55 3.97', key: 'r2' }],
  ['path', { d: 'M22 13h-4', key: 'r3' }],
  ['path', { d: 'M3 21a4 4 0 0 1 3.81-4', key: 'l1' }],
  ['path', { d: 'M3 5a4 4 0 0 0 3.55 3.97', key: 'l2' }],
  ['path', { d: 'M6 13H2', key: 'l3' }],
  ['path', { d: 'm8 2 1.88 1.88', key: 'left' }],
  ['path', { d: 'M9 7.13V6a3 3 0 1 1 6 0v1.13', key: 'head' }],
])

export type Picker = 'deployments' | 'variables' | 'jobs' | 'domains' | 'stores' | 'machines'
type Destination = {
  label: string
  href: string
  Icon: LucideIcon
  search?: { view: 'databases' }
  picker?: Picker
  count?: string | number
  disabled?: string
  instance?: boolean
  action?: () => void
}

const sandboxes = '/deployments/sandboxes'

// Shortcuts keep their original product owners, tabs and URLs.
export function hostingGroups(products: Product[], info?: HostingInfo) {
  const allowed = new Set(products.flatMap((product) => product.pages
    .filter((page) => !page.badge).map((page) => page.href)))
  const soon = (label: string, Icon: LucideIcon): Destination => ({ label, Icon, href: '', disabled: 'Coming soon' })
  const planned = (label: string, Icon: LucideIcon) => info?.project ? [soon(label, Icon)] : []
  const groups: Array<{ name: string; links: Destination[] }> = [
    { name: '', links: [
      { label: 'Overview', href: '/hosting', Icon: LayoutGrid },
      { label: 'Deployments', href: sandboxes, Icon: Rocket, picker: 'deployments', count: info?.project && info.deployments.length },
      ...planned('Environments', Layers),
      { label: 'Variables', href: sandboxes, Icon: KeyRound, picker: 'variables' },
    ] },
    { name: 'Run', links: [
      { label: 'Databases', href: sandboxes, search: { view: 'databases' }, Icon: Database,
        picker: info?.stores.length ? 'stores' : undefined },
      { label: 'Storage', href: '/storage/overview', Icon: FolderOpen },
      { label: 'Functions', href: '/deployments/functions', Icon: Braces },
      { label: 'Jobs', href: sandboxes, Icon: Clock, picker: 'jobs' },
      { label: 'Sandboxes', href: sandboxes, Icon: Box, picker: info?.project ? 'machines' : undefined },
      { label: 'Sites', href: '/sites', Icon: Globe },
      ...planned('Flags', Flag),
    ] },
    { name: 'Watch', links: [
      { label: 'Logs', href: '/observability/logs', Icon: ScrollText },
      { label: 'Traces', href: '/observability/traces', Icon: ChartGantt },
      ...planned('Traffic', Activity),
      { label: 'Issues', href: '/observability/issues', Icon: Bug, count: info?.issues },
      { label: 'Alerts', href: '/observability/alerts', Icon: Bell },
    ] },
    { name: 'AI', links: [
      { label: 'Agents', href: '/deployments/agents', Icon: Bot },
      { label: 'Models', href: '/vault/llm-providers', Icon: Sparkles },
    ] },
    { name: 'Network', links: [
      { label: 'Domains', href: sandboxes, Icon: Globe, picker: 'domains', count: info?.project ? info.domains.length : info?.waiting },
      ...planned('Firewall', ShieldCheck),
    ] },
    { name: info?.project ? 'Project' : 'Instance', links: [
      { label: 'Integrations', href: '/settings/integrations', Icon: Plug },
      { label: 'Activity', href: '/settings/events', Icon: History },
      info?.project
        ? { label: 'Settings', href: '', Icon: Settings, action: info.settings, disabled: info.settings ? undefined : 'Read only' }
        : { label: 'Settings', href: '/settings/general', Icon: Settings },
    ] },
  ]
  if (info?.project) {
    // Existing product shortcuts open the instance. A missing project
    // picker must never silently fall back to all resources in the instance.
    return groups.map(({ name, links }) => ({
      name,
      links: links.filter(({ href }) => !href || (allowed.has(href) && href !== '/sites')).map((link) => {
        if (!link.href || link.href === '/hosting') return link
        const picker = link.search ? 'stores' : link.picker
        if (!picker) return { ...link, instance: true }
        return { ...link, picker, disabled: info[picker]?.length ? undefined : 'None' }
      }),
    })).filter((group) => group.links.length)
  }
  return groups.map(({ name, links }) => ({
    name,
    links: links.filter(({ href, search, picker }) =>
      allowed.has(href) && (href !== '/sites' || info?.sites) && (!search || info?.databases) &&
      (!picker || info?.[picker]?.length)),
  })).filter((group) => group.links.length)
}
