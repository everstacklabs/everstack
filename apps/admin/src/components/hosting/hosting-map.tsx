import { useLayoutEffect, useRef, useState, type CSSProperties } from 'react'
import { AppCard } from './app-card'
import { connections } from './connections'
import type { HostingMap as MapData } from './map-model'
import { DatabaseCard, SandboxCard, SiteCard } from './resource-cards'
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

  return (
    <svg ref={ref} aria-hidden="true" className="hosting-lines" fill="none" stroke="currentColor" strokeWidth="1.5">
      {lines.map(({ start, end, path, source, target }) => {
        const group = active?.parentElement
        const hot = group?.hasAttribute('data-apps') ? group.children[source] === active : group?.children[target] === active
        return (
          <g key={`${source}:${target}`} className={hot ? 'text-brand-main-50' : 'text-brand-main-400'}>
            <path d={path} />
            <circle cx={start[0]} cy={start[1]} r="3" />
            <circle cx={end[0]} cy={end[1]} r="3" />
          </g>
        )
      })}
    </svg>
  )
}

export function HostingMap({ map }: { map: MapData }) {
  const { apps, databases, sandboxes, sites } = map
  const resources = databases.length + sandboxes.length + sites.length
  const columns = Math.max(2, Math.min(4, Math.max(apps.length, resources)))
  const linked = apps.some((app) => app.databases.length > 0)
  return (
    <section aria-label="Hosting map" className="hosting-map" style={{ '--map-columns': columns } as CSSProperties}>
      {apps.length > 0 && (
        <div data-apps className="hosting-grid">
          {apps.map((app) => <AppCard key={app.id} app={app} />)}
        </div>
      )}
      {linked && <Connections map={map} />}
      {resources > 0 && (
        <div data-resources className="hosting-grid">
          {databases.map((database) => <DatabaseCard key={database.id} database={database} />)}
          {sites.map((site) => <SiteCard key={site.id} site={site} />)}
          {sandboxes.map((read) => <SandboxCard key={read.sandbox.id} read={read} />)}
        </div>
      )}
    </section>
  )
}
