import { SiNextdotjs } from '@everstack/ui/icons'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import type { Resource } from '@/server/hosting-projects'

export { DatabasePair, githubLink, starts, type Repository, type Start, type StartPage } from './start-registry'

export const SHOW_PRICES = false

export function PriceSlot({ label }: { label: string }) {
  return SHOW_PRICES ? <span className="start-meta">{label}</span> : null
}

export function resourceGroups(resources: Resource[]) {
  const groups = new Map<string, Resource[]>()
  for (const item of resources) {
    const key = item.kind + '/' + item.name
    if (!groups.has(key)) groups.set(key, [])
    groups.get(key)!.push(item)
  }
  return [...groups.values()]
}

export function TemplateMark() {
  return <><SiNextdotjs size={18} /><DatabaseLogo kind="postgres" className="size-[18px]" /></>
}
