import {
  Bell, Bot, Box, Braces, Bug, Database, FolderOpen, Globe, LayoutGrid,
  ListTree, ScrollText, Sparkles, type LucideIcon,
} from 'lucide-react'
import type { Product } from './products'

type Destination = {
  label: string
  href: string
  Icon: LucideIcon
  search?: { view: 'databases' }
}

// Shortcuts keep their original product owners, tabs and URLs.
export function hostingGroups(products: Product[], databases: boolean, sites: boolean) {
  const allowed = new Set(products.flatMap((product) => product.pages.map((page) => page.href)))
  const groups: Array<{ name: string; links: Destination[] }> = [
    { name: '', links: [
      { label: 'Overview', href: '/hosting', Icon: LayoutGrid },
    ] },
    { name: 'Run', links: [
      { label: 'Databases', href: '/deployments/sandboxes', search: { view: 'databases' }, Icon: Database },
      { label: 'Storage', href: '/storage/overview', Icon: FolderOpen },
      { label: 'Functions', href: '/deployments/functions', Icon: Braces },
      { label: 'Sandboxes', href: '/deployments/sandboxes', Icon: Box },
      { label: 'Sites', href: '/sites', Icon: Globe },
    ] },
    { name: 'Watch', links: [
      { label: 'Logs', href: '/observability/logs', Icon: ScrollText },
      { label: 'Traces', href: '/observability/traces', Icon: ListTree },
      { label: 'Issues', href: '/observability/issues', Icon: Bug },
      { label: 'Alerts', href: '/observability/alerts', Icon: Bell },
    ] },
    { name: 'AI', links: [
      { label: 'Agents', href: '/deployments/agents', Icon: Bot },
      { label: 'Models', href: '/vault/llm-providers', Icon: Sparkles },
    ] },
  ]
  return groups.map(({ name, links }) => ({
    name,
    links: links.filter(({ href, search }) =>
      allowed.has(href) && (href !== '/sites' || sites) && (!search || databases)),
  })).filter((group) => group.links.length)
}
