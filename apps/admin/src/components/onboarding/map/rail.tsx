// The step rail: one track at a time, its steps in order. A finished step
// shows its result, the open one shows where, why, what to do, what happens
// when it works and what to check when nothing does.
import type { ReactNode } from 'react'
import {
  AppWindow,
  ArrowRight,
  BotMessageSquare,
  Check,
  CodeXml,
  ExternalLink,
  KeyRound,
  Lock,
  Map as MapIcon,
  Monitor,
  Server,
  SquareTerminal,
  X,
  type LucideIcon,
} from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import {
  clockLabel,
  countLit,
  type MapProgress,
  type MapTrack,
  type TrackId,
} from '@/lib/onboarding-map/progress'
import { STEPS, WHERE, type StepContext, type Where } from './steps'
import { Waiting } from './parts'

const WHERE_ICON: Record<Where, LucideIcon> = {
  here: Monitor,
  code: CodeXml,
  term: SquareTerminal,
  provider: ExternalLink,
  runs: Server,
  tab: AppWindow,
}

export function RailFrame({
  docked,
  label,
  children,
}: {
  docked: boolean
  label: string
  children: ReactNode
}) {
  return (
    <aside
      aria-label={label}
      className={cn(
        'rounded-xl px-4 pb-5 pt-4',
        docked
          ? 'es-floating absolute bottom-3 left-3 top-3 z-20 w-[400px] overflow-y-auto animate-in fade-in-0 slide-in-from-left-4 duration-300 ease-out-strong motion-reduce:animate-none'
          : 'es-raised',
      )}
    >
      {children}
    </aside>
  )
}

export function RailHeader({
  eyebrow,
  title,
  count,
  onClose,
}: {
  eyebrow: string
  title: string
  count?: string
  onClose: () => void
}) {
  return (
    <header className="es-rule-b flex items-start gap-2.5 pb-3">
      <div className="min-w-0">
        <div className="text-xs text-brand-main-400">{eyebrow}</div>
        <h2 className="font-head text-lg font-semibold leading-tight text-brand-main-50">{title}</h2>
      </div>
      {count && <span className="ml-auto whitespace-nowrap pt-5 text-xs text-brand-main-400">{count}</span>}
      <Button
        type="button"
        variant="transparent"
        size="icon"
        onClick={onClose}
        aria-label="Close"
        className={cn('size-7 shrink-0 text-brand-main-400', !count && 'ml-auto')}
      >
        <X />
      </Button>
    </header>
  )
}

export function WhenItWorks({ children }: { children: ReactNode }) {
  return (
    <div className="es-tone-ok mt-3.5 flex gap-2 rounded-lg bg-[var(--tone-soft)] px-2.5 py-2 text-xs text-[var(--tone)]">
      <MapIcon className="mt-0.5 size-3 shrink-0" strokeWidth={2.2} />
      <p>
        <b className="font-semibold">When it works:</b> {children}
      </p>
    </div>
  )
}

export function Stuck({ items }: { items: readonly string[] }) {
  return (
    <details className="mt-2.5 text-xs text-brand-main-200">
      <summary className="cursor-pointer font-medium text-brand-main-100">Nothing happening?</summary>
      <ul className="mt-1.5 grid list-disc gap-1 pl-4">
        {items.map((item) => (
          <li key={item}>{item}</li>
        ))}
      </ul>
    </details>
  )
}

function StepNumber({ state, n }: { state: 'done' | 'current' | 'later'; n: number }) {
  return (
    <span
      className={cn(
        'grid size-[22px] place-items-center rounded-full text-[11px] font-semibold transition-colors duration-300 ease-out-strong',
        state === 'done' && 'bg-[var(--es-ok)] text-brand-main-950',
        state === 'current' && 'bg-brand-main-50 text-brand-main-950',
        state === 'later' && 'text-brand-main-400 shadow-[inset_0_0_0_1.5px_var(--es-edge-strong)]',
      )}
    >
      {state === 'done' ? <Check className="size-3" strokeWidth={2.5} /> : n}
    </span>
  )
}

const ROW = 'es-rule-b grid grid-cols-[22px_minmax(0,1fr)] gap-2.5 py-3'

export function TrackRail({
  docked,
  track,
  index,
  progress,
  lit,
  pending,
  locked,
  selected,
  ctx,
  suggested,
  renderActions,
  onSelect,
  onOpen,
  onGoKey,
  onClose,
}: {
  docked: boolean
  track: MapTrack
  index: number
  progress: MapProgress
  lit: ReadonlySet<string>
  pending: ReadonlySet<string>
  // The track waits on a model key.
  locked: boolean
  // The open step.
  selected: string | null
  ctx: StepContext
  suggested: TrackId | null
  renderActions: (stepId: string) => ReactNode
  onSelect: (stepId: string) => void
  onOpen: (target: TrackId | 'kit') => void
  onGoKey: () => void
  onClose: () => void
}) {
  const n = countLit(track.steps, lit)
  const total = track.steps.length
  const stepNo = (id: string) => track.steps.indexOf(id) + 1
  const next = progress.tracks.find((t) => t.id === suggested)

  return (
    <RailFrame docked={docked} label={`${track.name} steps`}>
      <RailHeader
        eyebrow={`${index + 1} of ${progress.tracks.length} parts`}
        title={track.name}
        count={`${n} of ${total} done`}
        onClose={onClose}
      />

      {n < total && (
        <button
          type="button"
          onClick={() => onOpen('kit')}
          className="mt-3 flex w-full items-center gap-2.5 rounded-lg bg-brand-main-800 px-3 py-2 text-left text-xs font-medium text-brand-main-50 outline-none transition-colors duration-150 hover:bg-brand-main-700 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/60"
        >
          <BotMessageSquare className="size-3.5 shrink-0" />
          Or hand this part to your coding agent
          <ArrowRight className="ml-auto size-3.5 shrink-0" />
        </button>
      )}

      {locked ? (
        <>
          <div className="mt-3.5 grid justify-items-start gap-2 rounded-lg bg-brand-main-800 p-3.5">
            <Lock className="size-4 text-brand-main-200" />
            <b className="text-sm font-semibold text-brand-main-50">Agents run on your own key</b>
            <p className="text-sm text-brand-main-200">
              Free requests cannot call tools, so agents need a model key. Add one under Route calls. It
              takes about a minute, and this part unlocks on the map when you do.
            </p>
            <Button type="button" size="sm" onClick={onGoKey}>
              <KeyRound />
              Go to the key step
            </Button>
          </div>
          {track.steps.map((id) => (
            <div key={id} className={ROW}>
              <StepNumber state="later" n={stepNo(id)} />
              <div className="text-sm font-medium text-brand-main-200">{STEPS[id]?.title ?? id}</div>
            </div>
          ))}
        </>
      ) : (
        track.steps.map((id) => {
          const step = STEPS[id]
          if (!step) return null
          if (lit.has(id)) {
            const at = clockLabel(progress, lit, id)
            return (
              <div key={id} className={ROW}>
                <StepNumber state="done" n={stepNo(id)} />
                <div>
                  <div className="text-sm font-semibold text-brand-main-50">{step.title}</div>
                  <div className="mt-0.5 text-xs text-brand-main-400">
                    {step.done}
                    {at ? ` at ${at}` : ''}
                  </div>
                </div>
              </div>
            )
          }
          if (id !== selected) {
            return (
              <div key={id} className={ROW}>
                <StepNumber state="later" n={stepNo(id)} />
                <div>
                  <button
                    type="button"
                    onClick={() => onSelect(id)}
                    className="block w-full rounded text-left text-sm font-medium text-brand-main-200 outline-none transition-colors duration-150 hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/60"
                  >
                    {step.title}
                  </button>
                  <div className="mt-0.5 text-xs text-brand-main-400">
                    {WHERE[step.where]}, {step.time}
                  </div>
                </div>
              </div>
            )
          }
          const Icon = WHERE_ICON[step.where]
          const blockedBy = step.needs && !lit.has(step.needs) && track.steps.includes(step.needs) ? step.needs : null
          return (
            <div key={id} className={ROW} data-step={id}>
              <StepNumber state="current" n={stepNo(id)} />
              <div className="min-w-0">
                <div className="text-sm font-semibold text-brand-main-50">{step.title}</div>
                <div className="mt-1 flex flex-wrap items-center gap-2.5 text-xs text-brand-main-400">
                  <span className="inline-flex h-[22px] items-center gap-1.5 rounded-md bg-brand-main-800 px-2 font-medium text-brand-main-100">
                    <Icon className="size-3" strokeWidth={2.2} />
                    {WHERE[step.where]}
                  </span>
                  <span>{step.time}</span>
                </div>
                <p className="mt-1.5 text-sm text-brand-main-200">{step.why(ctx)}</p>
                {pending.has(id) ? (
                  <div className="mt-3">
                    <Waiting>It worked. Landing on the map.</Waiting>
                  </div>
                ) : blockedBy ? (
                  <div className="mt-2.5 grid justify-items-start gap-2 rounded-lg bg-brand-main-800 p-3.5">
                    <p className="text-sm text-brand-main-200">
                      Do step {stepNo(blockedBy)} first: {STEPS[blockedBy]?.title.toLowerCase()}.
                    </p>
                    <Button type="button" variant="ghost" size="sm" onClick={() => onSelect(blockedBy)}>
                      Go to step {stepNo(blockedBy)}
                    </Button>
                  </div>
                ) : (
                  renderActions(id)
                )}
                <WhenItWorks>{step.then}</WhenItWorks>
                {step.stuck && <Stuck items={step.stuck} />}
              </div>
            </div>
          )
        })
      )}

      {n === total && (
        <div className="mt-3.5 grid justify-items-start gap-2 text-sm text-brand-main-200">
          <b className="font-head text-base font-semibold text-brand-main-50">{track.name}: done</b>
          {next && next.id !== track.id && (
            <>
              <span>Next on the map:</span>
              <Button type="button" size="sm" onClick={() => onOpen(next.id)}>
                {next.name}
              </Button>
            </>
          )}
        </div>
      )}
    </RailFrame>
  )
}
