import { Link } from '@tanstack/react-router'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { ArrowUpRight, Globe, TriangleAlert } from 'lucide-react'
import { useRef, type ReactNode } from 'react'
import { useActiveTabVisible } from '@/components/layout/shell/use-active-tab-visible'
import { publicAddress } from '@/lib/hosting-address'
import { replayBlock } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import './hosting-page.css'
import './detail-page.css'

export function StateDot({ label, positive, negative, waiting }: {
  label: string; positive?: boolean; negative?: boolean; waiting?: boolean
}) {
  return (
    <span className={cn('hd-state', negative && 'text-danger')}>
      <span aria-hidden className={cn('size-[7px] shrink-0 rounded-full', positive ? 'bg-[var(--hosting-live)]' :
        waiting ? 'bg-[var(--es-warn)]' : 'bg-current')} />
      {label}
    </span>
  )
}

export function DetailHeading({ mark, name, status, children, actions }: {
  mark: ReactNode; name: string; status: ReactNode; children?: ReactNode; actions?: ReactNode
}) {
  return (
    <header className="hd-heading">
      <div className="flex min-w-0 flex-1 items-center gap-3">
        {mark}
        <div className="min-w-0 flex-1">
          <h1 className="text-xl leading-[26px] font-semibold tracking-[-0.012em] text-brand-main-50">{name}</h1>
          <div className="hd-subtitle">{status}{children}</div>
        </div>
      </div>
      {actions && <div className="flex min-w-0 flex-wrap items-center gap-3">{actions}</div>}
    </header>
  )
}

export function DetailTabs({ active, children, center }: { active: string; children: ReactNode; center?: boolean }) {
  const nav = useRef<HTMLElement>(null)
  useActiveTabVisible(nav, active, center)
  return <nav aria-label="Sections" ref={nav} className="hd-tabs scrollbar-hide">{children}</nav>
}

export function DetailLoading({ kind, tab }: { kind: 'App' | 'Database' | 'Release'; tab?: string }) {
  return (
    <div role="status" aria-busy="true" className="hosting-page hd-page">
      <span className="sr-only">Loading {kind.toLowerCase()}</span>
      <header className="hd-heading">
        <SkelBlock className="size-7 rounded-md" />
        <div className="grid h-[46px] content-center gap-1.5">
          <SkelLine className="w-36" /><SkelLine className="w-24" />
        </div>
      </header>
      {kind !== 'Release' && (
        <div className="hd-tabs items-center">
          {Array.from({ length: kind === 'App' ? 6 : 2 }, (_, index) => <SkelLine key={index} className="w-12 shrink-0" />)}
        </div>
      )}
      {tab ? <SkelBlock className="h-56 rounded-[11px]" /> : (
        <div className="hd-columns">
          <SkelBlock className={kind === 'Database' ? 'h-60 rounded-[11px]' :
            kind === 'Release' ? 'aspect-[1.9] rounded-[11px]' : 'aspect-[1.7] rounded-[11px] border-t-[44px] border-transparent box-content'} />
          <div className="grid content-start gap-5">
            <SkelLine className="w-24" />
            {[0, 1, 2].map((item) => <SkelBlock key={item} className="h-8 rounded-md" />)}
          </div>
        </div>
      )}
    </div>
  )
}

export function DetailMessage({ title, children, retry, appId }: {
  title: string; children?: ReactNode; retry?: () => void; appId?: string
}) {
  return (
    <div className="hosting-page hd-page">
      <div className="hd-empty min-h-80" role={retry ? 'alert' : 'status'}>
        <h1 className="text-base font-medium text-brand-main-50">{title}</h1>
        {children}
        <div className="mt-2 flex flex-wrap justify-center gap-3">
          {retry && <button type="button" className="hosting-control" onClick={retry}>Try again</button>}
          {appId
            ? <Link className="hosting-control" to="/hosting/apps/$sandboxId" state params={{ sandboxId: appId }}>Back to app</Link>
            : <Link className="hosting-control" to="/hosting">Back to overview</Link>}
        </div>
      </div>
    </div>
  )
}

export function Retry({ children, onRetry }: { children: ReactNode; onRetry: () => void }) {
  return (
    <div role="alert" className="hd-retry">
      <TriangleAlert size={15} aria-hidden /><span className="min-w-0 flex-1">{children}</span>
      <button type="button" className="hosting-control" onClick={onRetry}>Try again</button>
    </div>
  )
}

export function Address({ host, visit = true, icon = true, children }: {
  host: string; visit?: boolean; icon?: boolean; children?: ReactNode
}) {
  const url = publicAddress('https://' + host)
  const text = <>{icon && <Globe aria-hidden size={14} />}<span className="truncate">{children ?? host}</span></>
  return visit && url
    ? <a className="hd-address group" href={url.href} target="_blank" rel="noreferrer" {...replayBlock}>
        {text}<ArrowUpRight size={13} aria-hidden className="invisible group-hover:visible group-focus-visible:visible" />
      </a>
    : <span className="hd-address">{text}</span>
}

export function Setting({ label, detail, children }: { label: string; detail?: ReactNode; children?: ReactNode }) {
  return (
    <div className="hd-setting">
      <div className="min-w-0 flex-1">
        <div className="text-sm font-medium text-brand-main-50">{label}</div>
        {detail && <div className="hd-meta">{detail}</div>}
      </div>
      {children && <div className="min-w-0 max-w-full">{children}</div>}
    </div>
  )
}
