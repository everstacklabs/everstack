import { useEffect, useRef, useState } from 'react'
import {
  SiAstro, SiDjango, SiExpress, SiFastapi, SiFlask, SiNextdotjs, SiNodedotjs,
  SiNuxt, SiReact, SiSvelte, SiVite, SiVuedotjs,
} from '@everstack/ui/icons'
import { AppWindow, CirclePause, Cog, Hammer, MonitorOff, TriangleAlert } from 'lucide-react'
import { cn } from '@/lib/utils'
import { publicAddress } from '@/lib/hosting-address'
import type { AppNode } from './map-model'
import { ResourceLink } from './resource-link'

const frameworks = new Map([
  ['astro', SiAstro], ['django', SiDjango], ['express', SiExpress],
  ['fastapi', SiFastapi], ['flask', SiFlask], ['nextjs', SiNextdotjs],
  ['next', SiNextdotjs], ['node', SiNodedotjs], ['nodejs', SiNodedotjs],
  ['nuxt', SiNuxt], ['react', SiReact], ['svelte', SiSvelte],
  ['sveltekit', SiSvelte], ['vite', SiVite], ['vue', SiVuedotjs],
])

function LivePreview({ address }: { address: string }) {
  const viewport = useRef<HTMLDivElement>(null)
  const src = publicAddress(address)?.href
  const [visible, setVisible] = useState(false)
  useEffect(() => {
    if (!viewport.current || typeof IntersectionObserver === 'undefined') return
    let inView = false
    const update = () => setVisible(inView && !document.hidden)
    const observer = new IntersectionObserver(([entry]) => {
      inView = entry.isIntersecting && entry.intersectionRatio > 0
      update()
    }, { threshold: [0, 0.01] })
    observer.observe(viewport.current)
    document.addEventListener('visibilitychange', update)
    return () => {
      observer.disconnect()
      document.removeEventListener('visibilitychange', update)
    }
  }, [])
  return (
    <div ref={viewport} className="absolute inset-0">
      {visible && src && (
        <iframe
          title="Application preview"
          src={src}
          sandbox="allow-scripts"
          referrerPolicy="no-referrer"
          loading="lazy"
          tabIndex={-1}
          className="pointer-events-none absolute inset-0 h-[400%] w-[400%] origin-top-left scale-25 border-0"
        />
      )}
    </div>
  )
}

function Cover({ app }: { app: AppNode }) {
  if (!app.worker && app.status === 'Live' && app.preview) return <LivePreview address={app.preview} />
  const building = app.status === 'Building'
  const paused = ['Stopped', 'Sleeping', 'Archived'].includes(app.status)
  const Icon = app.attention ? TriangleAlert : building ? Hammer : paused ? CirclePause : app.worker ? Cog : MonitorOff
  const label = app.attention || (building ? 'Building release' : paused ? `Sandbox ${app.status.toLowerCase()}`
    : app.worker ? 'Background worker' : 'No preview')
  return (
    <div className="flex flex-col items-center gap-2 text-xs text-brand-main-300">
      <Icon className="size-6" strokeWidth={1.5} />
      {label}
    </div>
  )
}

export function AppCard({ app }: { app: AppNode }) {
  const key = app.framework?.toLowerCase().replaceAll('.', '')
  const Logo = (key && frameworks.get(key)) || (app.worker ? Cog : AppWindow)
  const alert = app.attention && app.status !== 'Live'
  return (
    <article className="hosting-card relative min-w-0">
      <div
        aria-hidden="true"
        inert
        className="relative grid aspect-[1.7] max-h-64 place-items-center overflow-hidden rounded-t-[inherit] bg-brand-main-950 light:bg-brand-main-900"
      >
        <Cover app={app} />
      </div>
      <ResourceLink
        resource={{ kind: app.worker ? 'sandbox' : 'app', id: app.id }}
        className="flex min-w-0 items-center gap-2.5 rounded-[inherit] px-3.5 py-3 outline-none after:absolute after:inset-0 after:rounded-[inherit]"
      >
        <Logo aria-hidden className="size-6 shrink-0 text-brand-main-100" />
        <span className="grid min-w-0 flex-1 gap-px">
          <span className="truncate text-sm font-medium text-brand-main-50">{app.name}</span>
          <span className="truncate text-xs text-brand-main-400">{app.worker ? 'Worker' : app.host || 'HTTP app'}</span>
        </span>
        <span className={cn('flex shrink-0 items-center gap-1.5 text-xs text-brand-main-300', alert && 'text-danger')}>
          <span aria-hidden className="size-1.5 rounded-full bg-current" />
          {app.status}
        </span>
      </ResourceLink>
      {app.databases.length > 0 && (
        <p className="px-3.5 pb-3 text-xs break-words text-brand-main-300 md:sr-only">
          Uses {app.databases.map((db) => db.name).join(', ')}
        </p>
      )}
    </article>
  )
}
