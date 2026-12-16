import { useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { Box } from 'lucide-react'
import type { AppDatabase } from '@/server/app-services'
import { AgentCard, AppCard } from './app-card'
import { connections } from './connections'
import { AppSkeleton, ResourceSkeleton } from './hosting-skeleton'
import type { HostingMap as MapData } from './map-model'
import type { useHostingMap } from './use-hosting-map'
import { BucketCard, DatabaseCard, SandboxCard, SiteCard } from './resource-cards'
import { ResourceLink } from './resource-link'
import './hosting-map.css'

function Connections({ map }: { map: MapData }) {
  const ref = useRef<SVGSVGElement>(null)
  const [lines, setLines] = useState<ReturnType<typeof connections>>([])
  const [active, setActive] = useState<Element | null>(null)
  useLayoutEffect(() => {
    const svg = ref.current
    const root = svg?.parentElement
    const top = root?.querySelector<HTMLElement>('[data-apps]')
    const bottom = root?.querySelector<HTMLElement>('[data-resources]')
    if (!svg || !root || !top || !bottom) return
    const cards = [...top.children, ...bottom.children]
    const draw = () => {
      const origin = svg.getBoundingClientRect()
      if (!origin.width) return setLines([])
      const measure = (element: Element) => {
        const box = element.getBoundingClientRect()
        return {
          left: box.left - origin.left, right: box.right - origin.left, width: box.width,
          top: box.top - origin.top, bottom: box.bottom - origin.top,
        }
      }
      const gap = parseFloat(getComputedStyle(top).gap) / 2
      setLines(connections(map, Array.from(top.children, measure), Array.from(bottom.children, measure), gap))
    }
    draw()
    const observer = new ResizeObserver(draw)
    observer.observe(root)
    cards.forEach((card) => observer.observe(card))
    const highlight = (event: Event) => setActive((event.target as Element).closest('.hosting-card'))
    const reset = () => setActive(null)
    root.addEventListener('pointerover', highlight)
    root.addEventListener('pointerleave', reset)
    root.addEventListener('focusin', highlight)
    root.addEventListener('focusout', reset)
    return () => {
      observer.disconnect()
      root.removeEventListener('pointerover', highlight)
      root.removeEventListener('pointerleave', reset)
      root.removeEventListener('focusin', highlight)
      root.removeEventListener('focusout', reset)
    }
  }, [map])

  const group = active?.parentElement
  const isActive = ({ source, target }: (typeof lines)[number]) =>
    group?.hasAttribute('data-apps') ? group.children[source] === active : group?.children[target] === active
  const highlighting = lines.some(isActive)
  return (
    <svg ref={ref} aria-hidden="true" className="hosting-lines" fill="none" stroke="currentColor" strokeWidth="1.5">
      {lines.map((line) => {
        const { start, end, path, source, target } = line
        return (
          <g key={`${source}:${target}`} className={isActive(line) ? 'is-active' : highlighting ? 'is-dim' : undefined}>
            <path d={path} />
            <circle cx={start[0]} cy={start[1]} r="3" />
            <circle cx={end[0]} cy={end[1]} r="3" />
          </g>
        )
      })}
    </svg>
  )
}

type MapProps = {
  data: Pick<ReturnType<typeof useHostingMap>, 'map'> & Partial<Pick<ReturnType<typeof useHostingMap>,
    'agentsPending' | 'bucketsPending' | 'databasesPending' | 'sitesPending' | 'scope'>>
  sandboxes?: { id: string; name: string }[]
  connect?: (id: string, trigger: HTMLButtonElement) => void
  selected?: AppDatabase
  eligible?: Set<string>
}

export function HostingMap({ data, connect, selected, eligible, sandboxes = [] }: MapProps) {
  const { map, agentsPending, bucketsPending, databasesPending, sitesPending } = data
  const { cards, apps, agents, buckets, databases, sites } = map
  const boxes = map.sandboxes.filter((read) => !read.pending && !read.failed)
  const resources = databases.length + buckets.length + sites.length + boxes.length + sandboxes.length
  const top = cards.length + agents.length
  const columns = Math.min(4, Math.max(2, top, resources))
  const linked = apps.some((app) => app.databases.length > 0)

  return (
    <section aria-label="Hosting map" className="hosting-map" style={{ '--map-columns': columns } as CSSProperties}>
      {(top > 0 || agentsPending) && (
        <div data-apps className="hosting-grid">
          {cards.map((card) => 'sandbox' in card
            ? <SandboxCard key={card.sandbox.id} read={card} />
            : <AppCard key={card.id} app={card} connect={eligible?.has(card.id) ? selected : undefined} />)}
          {agents.map((agent) => <AgentCard key={agent.id} agent={agent} />)}
          {agentsPending && <div role="status" aria-label="Loading agents"><AppSkeleton /></div>}
        </div>
      )}
      {linked && <Connections map={map} />}
      {(resources > 0 || databasesPending || bucketsPending || sitesPending) && (
        <div data-resources className="hosting-grid">
          {databases.map((database) => (
            <DatabaseCard key={database.id} database={database} apps={apps}
              connect={connect && data.scope?.editDatabase(database.id) ? connect : undefined} />
          ))}
          {databasesPending && <ResourceSkeleton label="Loading databases" />}
          {buckets.map((bucket) => <BucketCard key={bucket.id} bucket={bucket} />)}
          {bucketsPending && <ResourceSkeleton label="Loading buckets" />}
          {sites.map((site) => <SiteCard key={site.id} site={site} />)}
          {sitesPending && <ResourceSkeleton label="Loading sites" />}
          {boxes.map((read) => <SandboxCard key={read.sandbox.id} read={read} />)}
          {sandboxes.map(({ id, name }) => (
            <ResourceLink key={'sandbox/' + id} className="hosting-card hosting-data" resource={{ id, kind: 'sandbox' }}>
              <Box size={26} aria-hidden className="shrink-0" />
              <span className="grid min-w-0">
                <span className="truncate text-sm leading-[19px] font-medium text-brand-main-50">{name}</span>
                <span className="text-xs leading-[17px] text-brand-main-400">Sandbox</span>
              </span>
            </ResourceLink>
          ))}
        </div>
      )}
    </section>
  )
}
