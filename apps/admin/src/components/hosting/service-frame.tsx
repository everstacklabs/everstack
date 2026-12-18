import { useEffect, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Layers, Lock, X } from 'lucide-react'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import { AppMark } from './app-card'
import { mapTarget, type ProjectService } from './project-navigation'
import { ResourceLink } from './resource-link'
import './service.css'

function StackLinks({ service }: { service: ProjectService }) {
  const { item, model: { map } } = service
  if (item.kind === 'sandbox') return null
  const database = map.databases.find((db) => db.id === item.service_id)
  const apps = database ? map.apps.filter((app) => database.linked_apps.includes(app.id)) : []
  const stores = map.apps.find((app) => app.id === item.sandbox_id)?.databases ?? []
  if (!apps.length && !stores.length) return null
  return (
    <div className="service-stack hd-meta">
      <span>{database ? 'Used by' : 'Uses'}</span>
      {stores.map((db) => (
        <ResourceLink key={db.id} resource={{ kind: 'database', id: db.id }} className="service-chip">
          <DatabaseLogo kind={db.kind} className="size-3.5" /><span className="truncate">{db.name}</span>
        </ResourceLink>
      ))}
      {apps.map((app) => (
        <ResourceLink key={app.id} resource={{ kind: 'app', id: app.id }} className="service-chip">
          <AppMark app={app} className="size-3.5" /><span className="truncate">{app.name}</span>
        </ResourceLink>
      ))}
    </div>
  )
}

export function ServiceFrame({ service, mark, status, address, action, children }: {
  service: ProjectService; mark: ReactNode; status: ReactNode; address: ReactNode; action?: ReactNode; children: ReactNode
}) {
  const navigate = useNavigate()
  const target = mapTarget(service)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.isComposing || event.repeat) return
      const targetElement = event.target
      if (targetElement instanceof Element && targetElement.closest('textarea, select, [contenteditable], .xterm')) return
      if (targetElement instanceof HTMLInputElement && (targetElement.type !== 'search' || targetElement.value)) return
      // Let open overlays consume Escape first, including those in portals.
      if (document.querySelector('[role="dialog"], [role="alertdialog"], [role="menu"], [role="listbox"], [data-radix-popper-content-wrapper]')) return
      event.preventDefault()
      void navigate(target)
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [navigate, target])
  return (
    <div className="hosting-page hd-page project-service" {...replayMask}>
      <header className="service-heading">
        <span className="service-logo">{mark}</span>
        <div className="service-title min-w-0">
          <h1 className="truncate text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">{service.item.name}</h1>
          <div className="hd-subtitle">
            {status}
            <Link {...target} className="service-environment hd-link inline-flex items-center gap-1 min-[861px]:hidden"><Layers size={13} aria-hidden />Production</Link>
            {address}
          </div>
        </div>
        <div className="service-actions">
          {action}
          <Link {...target} className="hd-icon" aria-label="Back to project map"><X size={16} aria-hidden /></Link>
        </div>
        <StackLinks service={service} />
      </header>
      {children}
    </div>
  )
}

export const ownerOnly = 'Owners only in Production'

export function LockedTab({ name, reason = 'Coming soon' }: { name: string; reason?: string }) {
  return (
    <button type="button" disabled {...replayBlock} title={reason} className="service-locked-tab">
      {name}<span className={reason === ownerOnly ? 'max-[860px]:sr-only' : undefined}>{reason}</span>
    </button>
  )
}

export function ReadOnlyBar() {
  return (
    <div className="service-bar" role="note">
      <Lock size={15} aria-hidden />
      <span className="min-w-0 flex-1"><b>You can look, not change.</b> Only owners and admins can change Production.</span>
      <button disabled type="button" className="hosting-control">Ask for access <span className="hd-meta">Coming soon</span></button>
    </div>
  )
}
