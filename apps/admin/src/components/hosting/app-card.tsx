import { useState } from 'react'
import { AppWindow, CirclePause, Cog, Hammer, MonitorOff, TriangleAlert } from 'lucide-react'
import { getApiBaseUrl } from '@/lib/api-url'
import { gatewayImageAddress } from '@/lib/hosting-address'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { frameworkFor, FrameworkLogo } from './framework-logo'
import type { AppNode } from './map-model'
import { ResourceLink } from './resource-link'

function StatusCover({ app }: { app: AppNode }) {
  const building = app.status === 'Building'
  const paused = ['Stopped', 'Sleeping', 'Archived'].includes(app.status)
  const Icon = app.attention ? TriangleAlert : building ? Hammer : paused ? CirclePause : app.worker ? Cog : MonitorOff
  const label = app.attention || (building ? 'Building release' : paused ? `Sandbox ${app.status.toLowerCase()}`
    : app.worker ? 'Background worker' : app.status)
  return (
    <div className="flex flex-col items-center gap-2 text-xs text-brand-main-300">
      <Icon className="size-6" strokeWidth={1.5} />
      {label}
    </div>
  )
}

export function AppCard({ app }: { app: AppNode }) {
  const framework = frameworkFor(app.framework)
  const live = !app.worker && app.status === 'Live'
  const [failedImage, setFailedImage] = useState<string>()
  const image = live && gatewayImageAddress(app.previewImage, getApiBaseUrl())
  const showImage = image && image !== failedImage
  const showBrand = live && !showImage
  const Icon = app.worker ? Cog : AppWindow
  const alert = app.attention && app.status !== 'Live'
  return (
    <ResourceLink resource={{ kind: app.worker ? 'sandbox' : 'app', id: app.id }} className="hosting-card block min-w-0">
      <div
        aria-hidden={!showBrand}
        className="relative grid aspect-[1.7] place-items-center overflow-hidden rounded-t-[inherit] bg-brand-main-950 light:bg-brand-main-900"
      >
        {showImage ? (
          <img {...replayBlock} src={image} alt="" loading="lazy" referrerPolicy="no-referrer"
            className="absolute inset-0 size-full object-cover object-top" onError={() => setFailedImage(image)} />
        ) : showBrand ? (
          <div className="grid w-full min-w-0 justify-items-center gap-3 px-4 text-brand-main-100">
            {framework ? <FrameworkLogo framework={framework} className="size-12" /> : <AppWindow aria-hidden className="size-11" strokeWidth={1.5} />}
            {app.host && <span className="max-w-full truncate text-xs text-brand-main-300">{app.host}</span>}
          </div>
        ) : <StatusCover app={app} />}
      </div>
      <div className="grid min-h-16 min-w-0 grid-cols-[auto_minmax(0,1fr)_auto] content-center items-center gap-x-2.5 gap-y-px px-3.5 py-3">
        {framework && !showBrand
          ? <FrameworkLogo framework={framework} className="row-span-2 size-6" />
          : <Icon aria-hidden className="row-span-2 size-5 text-brand-main-300" />}
        <span className="truncate text-sm font-medium text-brand-main-50">{app.name}</span>
        <span className={cn('flex items-center gap-1.5 text-xs text-brand-main-300', alert && 'text-danger')}>
          <span aria-hidden className="size-1.5 rounded-full bg-current" />
          {app.status}
        </span>
        <span className="col-span-2 truncate text-xs text-brand-main-400">
          {app.worker ? 'Worker' : (showBrand ? framework?.name : app.host) || 'HTTP app'}
        </span>
      </div>
      {app.databases.length > 0 && (
        <p className="px-3.5 pb-3 text-xs break-words text-brand-main-300 md:sr-only">
          Uses {app.databases.map((db) => db.name).join(', ')}
        </p>
      )}
    </ResourceLink>
  )
}
