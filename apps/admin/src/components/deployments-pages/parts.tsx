import { useEffect, useId, useRef, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Check, ChevronRight, ChevronsUpDown, CircleX, Info, Lock, Maximize2, Minimize2, Settings, X } from 'lucide-react'
import { ui } from '@everstack/ui'
import { MENU_ITEM } from '@/components/layout/shell/bar-menu'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { ScopeMetrics } from '@/server/hosting-scopes'
import type { TrailStep } from './adapters'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem } = ui

/**
 * The one frame every shared feature renders in. Compact, it is a slice of
 * a page and grows to full size through `grow`; full, it is that feature's
 * page, keeping the crumbs above it and offering the way back.
 */
export function Slice({ icon, title, meta, grow, full, back, trail, filters, actions, children, testId }: {
  icon: ReactNode
  title: string
  meta?: ReactNode
  /** The full-size address of this slice, under the same scope. */
  grow?: string
  full?: boolean
  back?: { to: string; label: string }
  trail?: ReactNode
  filters?: ReactNode
  actions?: ReactNode
  children: ReactNode
  testId?: string
}) {
  return (
    <section className={cn('dp-panel', full && 'dp-full')} data-testid={testId ?? 'slice'} aria-label={title}>
      <header className="dp-panel-head">
        <span className="dp-panel-icon" aria-hidden>{icon}</span>
        <h2>{title}</h2>
        {meta && <span className="dp-panel-meta" {...replayMask}>{meta}</span>}
        <span className="flex-1" />
        {actions}
        {full && back && (
          <Link to={back.to as never} className="dp-quiet">
            <Minimize2 aria-hidden size={14} /><span className="dp-hide-s">Back to <span {...replayMask}>{back.label}</span></span>
          </Link>
        )}
        {!full && grow && (
          <Link to={grow as never} className="dp-quiet dp-icon" aria-label={`Open ${title} in full`}><Maximize2 aria-hidden size={14} /></Link>
        )}
      </header>
      {trail && <div className="dp-trail-row">{trail}</div>}
      {filters && <div className="dp-filters">{filters}</div>}
      <div className="dp-panel-body">{children}</div>
    </section>
  )
}

/** One choice of a few, as a quiet control. Labels are fixed product text. */
export function Pick<V extends string>({ label, value, options, onPick }: {
  label: string
  value: V
  options: readonly { value: V; label: string }[]
  onPick: (value: V) => void
}) {
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <button type="button" className="dp-select">
          <span className="sr-only">{label}, </span>{options.find((o) => o.value === value)?.label}<ChevronsUpDown aria-hidden size={13} />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent className="min-w-44 p-1.5" align="start" sideOffset={6}>
        {options.map((o) => (
          <DropdownMenuItem key={o.value} className={MENU_ITEM} onSelect={() => onPick(o.value)} aria-current={o.value === value ? 'true' : undefined}>
            <span className="flex-1">{o.label}</span>{o.value === value && <Check aria-hidden size={15} />}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export type TrailLabel = { level: TrailStep['level']; label: string; mark?: ReactNode; to?: string; search?: object }

const numbers = new Intl.NumberFormat('en-US')

/**
 * The count trail: how many of the instance's lines this scope holds, at
 * each level. Each wider step widens the page; the instance step leaves
 * Deployments, and it is the only way out.
 */
export function CountTrail({ steps, labels, unit }: { steps: TrailStep[]; labels: TrailLabel[]; unit: string }) {
  const shown = labels.flatMap((label) => {
    const step = steps.find((s) => s.level === label.level)
    return step ? [{ ...label, step }] : []
  })
  if (!shown.length) return null
  const current = shown[shown.length - 1]
  return (
    <nav className="dp-trail" aria-label="Scope">
      {shown.map(({ level, label, mark, to, search, step }, i) => {
        const count = step.count === null ? 'many' : `${step.about ? 'about ' : ''}${numbers.format(step.count)}`
        const body = <>{mark}<span className="dp-trail-label" {...replayMask}>{label}</span><span className="dp-trail-count">{count}</span></>
        return (
          <span key={level} className="contents">
            {i > 0 && <ChevronRight aria-hidden size={13} className="dp-trail-sep" />}
            {level === current.level || !to
              ? <span className={cn('dp-trail-step', level === current.level && 'dp-on')} aria-current={level === current.level ? 'true' : undefined}>{body}</span>
              : <Link to={to as never} search={search as never} className="dp-trail-step" data-widen={level}>{body}</Link>}
          </span>
        )
      })}
      <span className="dp-trail-unit">{unit}</span>
    </nav>
  )
}

/**
 * What is wrong now, in one sentence, with the links that help. The quiet
 * variant is the one-line note on a thing that changed but is not broken.
 */
export function IncidentBanner({ quiet = false, lead, rest, links }: {
  quiet?: boolean
  lead: string
  rest?: string
  links?: { label: string; to: string }[]
}) {
  return (
    <div className={cn('dp-banner', quiet ? 'dp-banner-quiet' : 'dp-banner-bad')} role={quiet ? 'note' : 'alert'} data-testid="incident-banner">
      {quiet ? <Info aria-hidden size={15} /> : <CircleX aria-hidden size={16} />}
      <div className="min-w-0 flex-1">
        <p {...replayMask}><b>{lead}</b>{rest && <> {rest}</>}</p>
        {!!links?.length && (
          <div className="dp-banner-links">
            {links.map((link) => <Link key={link.to + link.label} to={link.to as never} className="dp-link">{link.label}<ArrowRight aria-hidden size={13} /></Link>)}
          </div>
        )}
      </div>
    </div>
  )
}

export type SetupRow = { key: string; label: string; value: ReactNode; to?: string; onOpen?: () => void }

/** What only this kind has. Each row opens a sheet over the page or an existing settings page. */
export function SetupPanel({ rows }: { rows: SetupRow[] }) {
  if (!rows.length) return null
  return (
    <section className="dp-panel" aria-label="Setup" data-testid="setup">
      <header className="dp-panel-head">
        <span className="dp-panel-icon" aria-hidden><Settings size={15} /></span>
        <h2>Setup</h2>
      </header>
      <div className="dp-panel-body dp-kv">
        {rows.map((row) => {
          const body = <><span className="dp-kv-key">{row.label}</span><span className="dp-kv-value" {...replayMask}>{row.value}</span><ChevronRight aria-hidden size={14} className="dp-kv-chev" /></>
          if (row.onOpen) return <button key={row.key} type="button" className="dp-kv-row" onClick={row.onOpen}>{body}</button>
          if (row.to) return <Link key={row.key} to={row.to as never} className="dp-kv-row">{body}</Link>
          return <div key={row.key} className="dp-kv-row">{body}</div>
        })}
      </div>
    </section>
  )
}

/**
 * Settings over the page, from Setup. It edits nothing itself: every change
 * goes through the thing's existing settings page. A caller who may not
 * change Production sees the same sheet, read only, and why.
 */
export function SetupSheet({ title, scopeLabel, locked, onClose, children, settings }: {
  title: string
  scopeLabel: string
  locked?: string
  onClose: () => void
  children: ReactNode
  /** The existing settings page that makes the change. */
  settings?: { to: string; label: string }
}) {
  const heading = useId()
  const close = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    close.current?.focus()
    const onKey = (event: KeyboardEvent) => { if (event.key === 'Escape') onClose() }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  return (
    <>
      <button type="button" className="dp-scrim" aria-label="Close" tabIndex={-1} onClick={onClose} />
      <aside className="dp-sheet" role="dialog" aria-modal="true" aria-labelledby={heading} data-testid="setup-sheet">
        <header className="dp-panel-head dp-sheet-head">
          <span className="dp-panel-icon" aria-hidden><Settings size={15} /></span>
          <h2 id={heading}>{title}</h2>
          <span className="dp-panel-meta" {...replayMask}>{scopeLabel}</span>
          <span className="flex-1" />
          <button ref={close} type="button" className="dp-quiet dp-icon" aria-label="Close" onClick={onClose}><X aria-hidden size={15} /></button>
        </header>
        {locked && <p className="dp-lock"><Lock aria-hidden size={13} />{locked}</p>}
        {children}
        {settings && !locked && (
          <div className="dp-sheet-foot">
            <Link to={settings.to as never} className="hosting-control">{settings.label}</Link>
          </div>
        )}
      </aside>
    </>
  )
}

const H = 110

function bucketsOf(metrics: ScopeMetrics, metric: string) {
  const sums = new Map<number, number>()
  for (const series of metrics.series) {
    if (series.metric !== metric) continue
    for (const p of series.points) {
      const at = Date.parse(p.bucket)
      sums.set(at, (sums.get(at) ?? 0) + p.value)
    }
  }
  return sums
}

const timeOf = (ms: number) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })

/**
 * The only chart component: requests (area) and failed requests (bars)
 * across the range, with release marks. One per screen, never on a card.
 */
/** How long one point of the series covers. */
export const bucketMs = (metrics: ScopeMetrics) => (metrics.range === '7d' ? 3_600_000 : 900_000)

/** `end`: what to call the right edge when it is no longer now. */
export function MetricsChart({ metrics, lastVisit, end }: { metrics: ScopeMetrics; lastVisit?: string | null; end?: string }) {
  const from = Date.parse(metrics.from)
  const to = Date.parse(metrics.to)
  const span = Math.max(1, to - from)
  const x = (ms: number) => ((ms - from) / span) * 100
  const requests = bucketsOf(metrics, 'requests')
  const failed = bucketsOf(metrics, 'failed_requests')
  const step = bucketMs(metrics)
  const slots: { at: number; req: number; bad: number }[] = []
  for (let at = from - (from % step); at < to; at += step) slots.push({ at, req: (requests.get(at) ?? 0) / (step / 60_000), bad: failed.get(at) ?? 0 })
  // The last slot is still filling: drawn, every line would end in a dip.
  const done = slots.filter((s) => s.at + step <= to)
  const top = Math.max(1 / 60, ...done.map((s) => s.req))
  const y = (v: number) => H - (v / top) * (H - 6)
  // Failures on their own scale along the bottom: a few failed requests
  // among thousands must still show.
  const badTop = Math.max(1, ...slots.map((s) => s.bad))
  const badY = (v: number) => H - (v / badTop) * H * 0.45
  const pts = done.map((s) => `${x(s.at + step / 2).toFixed(3)},${y(s.req).toFixed(2)}`)
  const area = pts.length ? `M0,${H}L${pts.join('L')}L100,${y(done[done.length - 1].req).toFixed(2)}L100,${H}Z` : ''
  const ticks: number[] = []
  const tickStep = metrics.range === '7d' ? 86_400_000 : 3 * 3_600_000
  for (let at = from - (from % tickStep) + tickStep; at < to - tickStep / 3; at += tickStep) ticks.push(at)
  const visit = lastVisit ? Date.parse(lastVisit) : NaN
  const showVisit = visit > from && visit < to
  // A tick label gives way to "Your last visit" and to "Now".
  const crowded = (at: number) => x(at) < 4 || x(at) > (end ? 82 : 92) || (showVisit && Math.abs(x(at) - x(visit)) < 9)
  return (
    <div className="dp-chart" data-testid="metrics-chart">
      <div className="dp-chart-plot">
        <svg viewBox={`0 0 100 ${H}`} preserveAspectRatio="none" aria-hidden>
          {area && <path className="dp-chart-area" d={area} />}
          {pts.length > 0 && <path className="dp-chart-line" d={`M${pts.join('L')}`} />}
          {slots.map((s) => {
            if (!s.bad) return null
            // The first and last slots reach past the plot: draw what is inside it.
            const left = Math.max(0, x(s.at))
            const right = Math.min(100, x(s.at + step * 0.8))
            return <rect key={s.at} className="dp-chart-bad" x={Math.min(left, 99.7)} width={Math.max(0.3, right - left)} y={badY(s.bad)} height={H - badY(s.bad)} />
          })}
        </svg>
        {ticks.map((at) => <span key={at} className="dp-chart-tick" style={{ left: `${x(at)}%` }} />)}
        {metrics.releases.map((r) => (
          <span key={r.release_id} className="dp-chart-mark" style={{ left: `${x(Date.parse(r.at))}%` }} />
        ))}
        {slots.every((s) => s.req === 0) && <span className="dp-chart-none">No requests in this range</span>}
        {showVisit && <span className="dp-chart-visit" style={{ left: `${x(visit)}%` }} />}
      </div>
      <div className="dp-chart-axis" aria-hidden>
        {ticks.map((at, i) => !crowded(at) && (
          <span key={at} className={cn(i % 2 === 1 && 'dp-hide-s')} style={{ left: `${x(at)}%` }}>
            {metrics.range === '7d' ? new Date(at).toLocaleDateString([], { weekday: 'short' }) : timeOf(at)}
          </span>
        ))}
        {showVisit && <span className="dp-chart-visit-label" style={{ left: `${x(visit)}%` }}>Your last visit</span>}
        <span className="dp-chart-now">{end ?? 'Now'}</span>
      </div>
    </div>
  )
}

/** A figure under the chart or in place of one: label above, value below. */
export function Figures({ items }: { items: { label: string; value: ReactNode; tone?: 'bad' | 'warn' }[] }) {
  if (!items.length) return null
  return (
    <div className="dp-figures">
      {items.map((item) => (
        <div key={item.label}><span className="dp-meta">{item.label}</span><b className={cn(item.tone && `dp-${item.tone}`)}>{item.value}</b></div>
      ))}
    </div>
  )
}

/** The page says it cannot load rather than guessing. */
export function PageNotice({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <div className="dp-notice" role="status">
      <b>{title}</b>
      {children && <span className="dp-meta">{children}</span>}
    </div>
  )
}
