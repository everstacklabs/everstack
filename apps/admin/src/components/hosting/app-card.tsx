import { createContext, useContext, useEffect, useState, type ReactNode } from 'react'
import { CirclePause, Cog, GitBranch, Hammer, MonitorOff, TriangleAlert } from 'lucide-react'
import { timeAgo } from '@/components/deployments/sandbox/sandbox-model'
import { getActiveOrgId } from '@/lib/active-org'
import { releaseImageUrl } from '@/server/sandbox-app'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { AgentMark } from './brand-mark'
import { frameworkFor, FrameworkLogo } from './framework-logo'
import type { AppDatabase } from '@/server/app-services'
import type { AgentNode } from './inventory'
import type { AppNode } from './map-model'
import { ResourceLink } from './resource-link'
import { WorkerOutput } from './worker-output'
import './app-card.css'

function StatusCover({ app }: { app: AppNode }) {
  const building = app.status === 'Building'
  const paused = ['Stopped', 'Sleeping', 'Archived'].includes(app.status)
  const Icon = app.attention ? TriangleAlert : building ? Hammer : paused ? CirclePause : MonitorOff
  const label = app.attention || (building ? 'Building release' : paused ? `Sandbox ${app.status.toLowerCase()}` : app.status)
  return (
    <div className="grid h-full place-content-center justify-items-center gap-2 text-brand-main-300">
      <Icon className="size-6" strokeWidth={1.5} />
      {label}
    </div>
  )
}

// Keyed by the complete gateway path. A previous release's blob cannot
// survive even the first render after switching releases or instances.
function useReleaseAsset(url: string | undefined, org: string | null, icon = false, failed = false) {
  const [asset, setAsset] = useState<{ url: string; org: string | null; src: string }>()
  useEffect(() => {
    if (!url || failed) {
      setAsset(undefined)
      return
    }
    const address = url
    const controller = new AbortController()
    const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(15_000)])
    let objectUrl: string | undefined
    async function load() {
      const res = await fetch(address, {
        method: 'GET', credentials: 'include', cache: 'no-store', redirect: 'error',
        headers: org ? { 'x-org-id': org } : undefined,
        referrerPolicy: 'no-referrer', signal,
      })
      if (!res.ok || res.headers.get('Content-Type') !== 'image/png') return
      const blob = await res.blob()
      if (signal.aborted || !blob.size || blob.size > (icon ? 65_536 : 1_048_576)) return
      objectUrl = URL.createObjectURL(blob)
      setAsset({ url: address, org, src: objectUrl })
    }
    void load().catch(() => { /* Keep the ordinary card on abort or network failure. */ })
    return () => {
      controller.abort()
      if (objectUrl) URL.revokeObjectURL(objectUrl)
    }
  }, [url, org, icon, failed])

  return asset && asset.url === url && asset.org === org ? asset.src : undefined
}

// Share at most one icon and one screenshot across the mounted page. A
// long log or release list must not issue a request for every row.
const Assets = createContext<{ org: string | null; icon?: string; image?: string; mark?: string; cover?: string } | null>(null)

export function AppAssets({ app, showPreview, children }: { app: AppNode; showPreview: boolean; children: ReactNode }) {
  const org = getActiveOrgId()
  const preview = activePreview(app)
  const icon = preview?.icon ? releaseImageUrl(app.id, preview.releaseId, 'icon') : undefined
  const image = preview && showPreview ? releaseImageUrl(app.id, preview.releaseId, 'preview') : undefined
  const mark = useReleaseAsset(icon, org, true)
  const cover = useReleaseAsset(image, org)
  return <Assets.Provider value={{ org, icon, image, mark, cover }}>{children}</Assets.Provider>
}

export function ReleaseImage({ url, org, icon = false, children }: {
  url: string; org: string | null; icon?: boolean; children: ReactNode
}) {
  const [loaded, setLoaded] = useState(false)
  const [failed, setFailed] = useState(false)
  const assets = useContext(Assets)
  const shared = assets?.org === org && (icon ? assets.icon : assets.image) === url
  const local = useReleaseAsset(shared ? undefined : url, org, icon, failed)
  const src = shared ? (icon ? assets.mark : assets.cover) : local
  if (failed || !src) return children
  return (
    <>
      {!loaded && children}
      <img {...replayBlock} src={src} alt={icon ? 'App icon' : 'Active release screenshot'}
        loading="lazy" decoding="async" referrerPolicy="no-referrer"
        className={cn('absolute inset-0 size-full', icon ? 'object-contain' : 'object-cover object-top', !loaded && 'invisible')}
        onLoad={() => setLoaded(true)} onError={() => setFailed(true)} />
    </>
  )
}

function ReleaseCover({ app }: { app: AppNode }) {
  const framework = frameworkFor(app.framework)
  if (app.imageRelease && framework) {
    return <div className="grid h-full place-content-center"><FrameworkLogo framework={framework} className="size-10" /></div>
  }
  const release = app.release
  const byline = [release?.author, timeAgo(release?.when)].filter(Boolean).join(', ')
  return (
    <div className="hosting-release">
      <span className="line-clamp-2 text-sm font-medium text-brand-main-50">
        {release?.title || release?.source || 'HTTP app'}
      </span>
      {release?.ref && (
        <span className="flex min-w-0 items-center gap-1.5">
          <GitBranch className="size-3.5 shrink-0" /><span className="truncate font-mono">{release.ref}</span>
        </span>
      )}
      {byline && <span className="truncate text-brand-main-400">{byline}</span>}
    </div>
  )
}

function Caption({ item, detail, children }: { item: AppNode | AgentNode; detail: string; children: ReactNode }) {
  const live = item.status === 'Live' || item.status === 'Running'
  return (
    <div className="flex min-w-0 items-center gap-[11px] px-3.5 py-3 text-brand-main-50">
      {children}
      <div className="grid min-w-0 flex-1">
        <span className="truncate text-sm leading-[19px] font-medium">{item.name}</span>
        <span className="flex min-w-0 gap-2 text-xs leading-[17px] text-brand-main-400">
          <span className="truncate">{detail}</span>
          {'databases' in item && item.databases.length > 0 && (
            <span className="truncate min-[861px]:sr-only">Uses {item.databases.map((db) => db.name).join(', ')}</span>
          )}
        </span>
      </div>
      <span className={cn('flex items-center gap-1.5 text-xs leading-5 whitespace-nowrap text-brand-main-200',
        item.attention && !live && 'text-danger')}>
        <span aria-hidden className={cn('size-[7px] rounded-full', live ? 'bg-[var(--hosting-live)]' :
          item.status === 'Building' ? 'bg-[var(--es-warn)]' : 'bg-current')} />
        {item.status}
      </span>
    </div>
  )
}

function activePreview(app: AppNode) {
  // The environment snapshot identifies the serving release but has no
  // capture metadata. The two protected image endpoints may return 404.
  if (!app.worker && app.imageRelease) return { releaseId: app.imageRelease, icon: true }
  return !app.worker && (app.status === 'Live' || app.status === 'Building') && app.preview?.ready
    ? app.preview : undefined
}

export function AppMark({ app, className = 'size-6' }: { app: AppNode; className?: string }) {
  const org = getActiveOrgId()
  const framework = frameworkFor(app.framework)
  const preview = activePreview(app)
  const icon = preview?.icon && releaseImageUrl(app.id, preview.releaseId, 'icon')
  const mark = framework ? <FrameworkLogo framework={framework} className={cn(className, 'shrink-0')} />
    : app.worker ? <Cog aria-hidden className={cn(className, 'shrink-0')} />
      : <span aria-hidden className={cn(className, 'grid shrink-0 place-items-center rounded-md bg-[var(--es-press)] text-sm font-medium')}>{app.name.slice(0, 1).toUpperCase()}</span>
  return icon ? (
    <span className={cn('relative shrink-0', className)}>
      <ReleaseImage key={`${org}:${icon}`} url={icon} org={org} icon>{mark}</ReleaseImage>
    </span>
  ) : mark
}

export function AppCover({ app, fallback }: { app: AppNode; fallback?: ReactNode }) {
  const org = getActiveOrgId()
  const preview = activePreview(app)
  const image = preview && releaseImageUrl(app.id, preview.releaseId, 'preview')
  const active = app.status === 'Live' || app.status === 'Running'
  const cover = fallback ?? (!active ? <StatusCover app={app} /> : app.worker
    ? <WorkerOutput id={app.id} /> : <ReleaseCover app={app} />)
  return image ? <ReleaseImage key={`${org}:${image}`} url={image} org={org}>{cover}</ReleaseImage> : cover
}

export function AppCard({ app, connect }: { app: AppNode; connect?: AppDatabase }) {
  const framework = frameworkFor(app.framework)
  return (
    <ResourceLink resource={connect ? { kind: 'connect', id: app.id, database: connect.id }
      : { kind: 'app', id: app.id }} className="hosting-card">
      <div className="hosting-cover relative aspect-[1.7]">
        <AppCover app={app} />
        {connect && (
          <span className="hosting-connect">
            <span className="max-w-full truncate rounded-lg bg-[var(--es-control-bg)] px-3.5 text-sm leading-8 font-medium text-brand-main-50 shadow-[var(--es-shadow-button)]">
              Use {connect.name} here
            </span>
          </span>
        )}
      </div>
      <Caption item={app} detail={app.worker ? 'Worker' : app.host || framework?.name || 'HTTP app'}>
        <AppMark app={app} />
      </Caption>
    </ResourceLink>
  )
}

export function AgentCard({ agent }: { agent: AgentNode }) {
  return (
    <ResourceLink resource={{ kind: 'agent', id: agent.id }} className="hosting-card">
      <div className="hosting-cover aspect-[1.7]">
        <div className="hosting-release">
          {agent.description && <span className="line-clamp-2 text-brand-main-50">{agent.description}</span>}
          {agent.model && <span className="truncate font-mono text-brand-main-400">{agent.model}</span>}
          {!agent.description && !agent.model && <span>{agent.status}</span>}
        </div>
      </div>
      <Caption item={agent} detail="Agent"><AgentMark model={agent.model} /></Caption>
    </ResourceLink>
  )
}
