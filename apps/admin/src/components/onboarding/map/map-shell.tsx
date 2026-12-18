// The screen: the map, its progress strip, the rail and the hand-off bar.
// Presentational. It is given what is lit and what to render for a step's
// actions, and owns only what is on screen: which part is open, the size of
// the pane, the toast.
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react'
import { ArrowRight, Check, Timer } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import {
  AGENT_CONNECTED,
  allLit,
  clockLabel,
  countLit,
  nextStep,
  suggestTrack,
  type MapProgress,
  type TrackId,
} from '@/lib/onboarding-map/progress'
import { fitMap, LAYOUTS, RAIL_WIDTH, type Fit } from './layout'
import { INTRO, MapCanvas, type Coach, type MapFacts, type RailTarget } from './map-canvas'
import { createMomentEngine, type MomentEngine } from './moments'
import { TrackRail } from './rail'
import { STEPS, type StepContext } from './steps'
import type { MomentEnv } from './use-moments'

function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() => {
    try {
      return window.matchMedia('(prefers-reduced-motion: reduce)').matches
    } catch {
      return false
    }
  })
  useEffect(() => {
    let mq: MediaQueryList
    try {
      mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    } catch {
      return
    }
    const on = () => setReduced(mq.matches)
    mq.addEventListener?.('change', on)
    return () => mq.removeEventListener?.('change', on)
  }, [])
  return reduced
}

function usePaneSize(ref: RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ width: 1200, height: 800 })
  useLayoutEffect(() => {
    const el = ref.current
    if (!el) return
    const read = () => {
      const { width, height } = el.getBoundingClientRect()
      if (width > 0 && height > 0) setSize({ width, height })
    }
    read()
    if (typeof ResizeObserver === 'undefined') return
    const observer = new ResizeObserver(read)
    observer.observe(el)
    return () => observer.disconnect()
  }, [ref])
  return size
}

export interface MapShellProps {
  progress: MapProgress
  lit: ReadonlySet<string>
  pending: ReadonlySet<string>
  // The first read has been applied.
  ready: boolean
  // The progress read failed and there is nothing to show.
  failed?: boolean
  facts: Omit<MapFacts, 'provider'> & { provider: number }
  // The instance has free requests for the first call.
  trial: boolean
  engineRef: RefObject<MomentEngine | null>
  envRef: RefObject<MomentEnv>
  toast: string | null
  onToast: (text: string | null) => void
  renderActions: (stepId: string) => ReactNode
  renderKit: (props: { docked: boolean; onClose: () => void }) => ReactNode
  // Leave the map for the regular Home.
  onDismiss: () => void
  // For screenshots and tests: open this part on mount.
  initialOpen?: RailTarget | null
}

export function MapShell({
  progress,
  lit,
  pending,
  ready,
  failed = false,
  facts,
  trial,
  engineRef,
  envRef,
  toast,
  onToast,
  renderActions,
  renderKit,
  onDismiss,
  initialOpen,
}: MapShellProps) {
  const rootRef = useRef<HTMLDivElement>(null)
  const reduced = useReducedMotion()
  const size = usePaneSize(rootRef)
  const [open, setOpen] = useState<RailTarget | null>(initialOpen ?? null)
  const [picked, setPicked] = useState<Partial<Record<TrackId, string>>>({})
  const [moving, setMoving] = useState(false)
  const [handoffHidden, setHandoffHidden] = useState(false)

  const total = progress.steps.length
  const nLit = countLit(progress.steps, lit)
  const finale = ready && allLit(progress, lit)
  const agentsLocked = facts.agentsLocked && !lit.has('a1')
  const locked: ReadonlySet<TrackId> = agentsLocked ? new Set<TrackId>(['agent']) : new Set()
  const suggested = finale ? null : suggestTrack(progress, lit, locked)

  // The rail starts closed. A first visit draws the map in, piece by piece,
  // then points at where to start. It plays once per visit to this screen,
  // not on every remount of the drawing: opening the rail can swap the wide
  // drawing for the tall one.
  const [intro, setIntro] = useState<'waiting' | 'playing' | 'done'>('waiting')
  useEffect(() => {
    if (!ready || intro !== 'waiting') return
    setIntro(nLit === 0 && !reduced && open === null ? 'playing' : 'done')
  }, [ready, intro, nLit, reduced, open])
  useEffect(() => {
    if (intro !== 'playing') return
    const t = setTimeout(() => setIntro('done'), INTRO.end)
    return () => clearTimeout(t)
  }, [intro])

  // The finished map closes the rail and shows the whole drawing.
  useEffect(() => {
    if (finale) setOpen(null)
  }, [finale])

  const railOpen = open !== null
  // A first visit with nothing lit is told where to begin.
  const pointAt = intro === 'done' && nLit === 0 && !railOpen && !finale ? suggested : null
  const fit: Fit = fitMap(size.width, size.height, railOpen)
  const docked = fit.mode === 'docked'
  const layout = LAYOUTS[fit.layout]
  // A provider row this drawing does not show stands in as "more".
  const provider = layout.providers[facts.provider] ? facts.provider : layout.providers.length - 1

  // The engine works on this screen's own elements.
  useEffect(() => {
    const root = rootRef.current
    if (!root) return
    const engine = createMomentEngine(root, { reduced, toast: (text) => onToast(text) })
    engineRef.current = engine
    return () => {
      engine.dispose()
      if (engineRef.current === engine) engineRef.current = null
    }
  }, [reduced, engineRef, onToast])
  useEffect(() => {
    envRef.current = { provider, agentsLocked, locked }
  })

  // The toast leaves on its own.
  useEffect(() => {
    if (!toast) return
    const t = setTimeout(() => onToast(null), 2800)
    return () => clearTimeout(t)
  }, [toast, onToast])

  // A finished map keeps a little traffic moving, unless the tab is hidden
  // or motion is reduced.
  useEffect(() => {
    if (!finale || reduced) return
    const t = setInterval(() => {
      if (!document.hidden) engineRef.current?.ambient()
    }, 2400)
    return () => clearInterval(t)
  }, [finale, reduced, engineRef])

  // The drawing glides when the rail opens or closes, and only then: a
  // window resize should track the pointer, not lag behind it.
  const go = useCallback(
    (next: RailTarget | null) => {
      setOpen((prev) => {
        if ((prev === null) !== (next === null)) {
          setMoving(true)
          setTimeout(() => setMoving(false), 650)
        }
        return next
      })
    },
    [],
  )

  const track = open && open !== 'kit' ? progress.tracks.find((t) => t.id === open) : undefined
  const trackLocked = track ? locked.has(track.id) : false
  const selected = (() => {
    if (!track) return null
    const want = picked[track.id]
    if (want && !lit.has(want) && track.steps.includes(want)) return want
    return nextStep(track, lit)
  })()
  const ctx: StepContext = { trial, provider }

  const coach: Coach | null = (() => {
    if (!open || finale || pending.size > 0) return null
    if (open === 'kit') {
      const connected = lit.has(AGENT_CONNECTED)
      return connected || lit.has('r1') || lit.has('r2')
        ? { target: 'n-cc', label: connected ? 'Your agent' : 'Your agent appears here' }
        : null
    }
    if (trackLocked) return { target: `n-p${provider}`, label: 'Your key lands here' }
    const step = selected ? STEPS[selected] : undefined
    return step ? { target: step.watch(ctx), label: 'Watch here' } : null
  })()

  const firstName = progress.tracks.find((t) => t.id === suggested)?.name ?? 'Route calls'
  // One lit step has no span to time yet.
  const clock = nLit >= 2 ? clockLabel(progress, lit) : null
  const headline: [string, string] = !ready
    ? ['Your gateway', 'Reading where you are.']
    : finale
      ? [
          clock ? `Live in ${clock}` : 'Your stack is live',
          `Every part is lit${clock ? ', and that is your time to beat on the next project' : ''}. Your gateway is ready for real traffic.`,
        ]
      : nLit === 0
        ? [
            'Say hello to your gateway',
            trial
              ? `Your first request is on us. Start with ${firstName} and watch where it goes.`
              : `Start with ${firstName}: send one request and watch where it goes.`,
          ]
        : [
            'Your gateway, lighting up',
            `${nLit} of ${total} lit. Pick up where you left off, or try another part.`,
          ]

  const title = (
    <div>
      <h1 className="font-head text-2xl font-semibold leading-tight tracking-tight text-brand-main-50">
        {headline[0]}
      </h1>
      <p className="mt-1.5 text-sm text-brand-main-200">{failed ? 'Progress could not be read. Retrying.' : headline[1]}</p>
    </div>
  )

  const hud = (
    <div className={cn('grid gap-2', docked ? 'justify-items-end' : 'justify-items-start')}>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5">
        <span className="flex items-center gap-2 whitespace-nowrap text-xs text-brand-main-200">
          <span aria-hidden className="size-[7px] rounded-full bg-[var(--es-ok)]" />
          Gateway ready
        </span>
        {clock && (
          <span
            title="From your first step to your latest"
            className="inline-flex items-center gap-1.5 rounded-md bg-brand-main-800 px-1.5 py-0.5 font-mono text-xs tabular-nums text-brand-main-100"
          >
            <Timer className="size-3" strokeWidth={2.2} />
            {clock}
          </span>
        )}
        {finale ? (
          <Button type="button" size="sm" onClick={onDismiss}>
            Go to Home
            <ArrowRight />
          </Button>
        ) : (
          <button
            type="button"
            onClick={onDismiss}
            className="rounded text-xs text-brand-main-400 outline-none transition-colors duration-150 hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
          >
            Skip for now
          </button>
        )}
      </div>
      <div
        className={cn('flex max-w-full flex-wrap items-center gap-2', !total && 'hidden')}
        role="img"
        aria-label={`${nLit} of ${total} steps lit`}
      >
        {progress.tracks.map((t) => (
          <span key={t.id} className="flex gap-[3px]">
            {t.steps.map((id) => (
              <i
                key={id}
                data-ob={`pip-${id}`}
                className={cn(
                  'h-1.5 w-3.5 rounded-full transition-colors duration-300 ease-out-strong',
                  lit.has(id)
                    ? 'bg-[var(--es-ok)]'
                    : 'bg-brand-main-700 shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
                )}
              />
            ))}
          </span>
        ))}
        <span className="ml-1 text-xs tabular-nums text-brand-main-400">
          {nLit} of {total} lit
        </span>
      </div>
    </div>
  )

  const showHandoff =
    ready && !finale && !railOpen && !handoffHidden && lit.has('r1') && !lit.has('r2') && progress.steps.includes('r2')
  const handoff = showHandoff && (
    <div
      className={cn(
        'es-floating flex flex-wrap items-center gap-3 rounded-xl p-3 outline outline-[1.5px] -outline-offset-1 outline-[var(--es-info)] animate-in fade-in-0 slide-in-from-bottom-3 duration-300 ease-out-strong motion-reduce:animate-none',
        docked && 'absolute bottom-5 left-1/2 z-10 w-[min(680px,calc(100%-3rem))] -translate-x-1/2',
      )}
    >
      <span className="grid size-[26px] shrink-0 place-items-center rounded-full bg-brand-main-50 text-xs font-semibold text-brand-main-950">
        2
      </span>
      <div className="min-w-0 flex-[1_1_14rem]">
        <b className="block text-sm font-semibold text-brand-main-50">Now hand the rest to your coding agent</b>
        <span className="mt-0.5 block text-xs leading-snug text-brand-main-200">
          One prompt, our MCP server and the SDK. It wires your code, adds tracing and checks its work, and
          the map lights as each part goes live.
        </span>
      </div>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        onClick={() => {
          setHandoffHidden(true)
          setPicked((p) => ({ ...p, route: 'r2' }))
          go('route')
        }}
      >
        By hand
      </Button>
      <Button
        type="button"
        size="sm"
        onClick={() => {
          setHandoffHidden(true)
          go('kit')
        }}
      >
        Set up with my agent
        <ArrowRight />
      </Button>
    </div>
  )

  const rail = (() => {
    if (!open) return null
    if (open === 'kit') return renderKit({ docked, onClose: () => go(null) })
    if (!track) return null
    return (
      <TrackRail
        key={track.id}
        docked={docked}
        track={track}
        index={progress.tracks.indexOf(track)}
        progress={progress}
        lit={lit}
        pending={pending}
        locked={trackLocked}
        selected={selected}
        ctx={ctx}
        suggested={suggested}
        renderActions={renderActions}
        onSelect={(id) => setPicked((p) => ({ ...p, [track.id]: id }))}
        onOpen={go}
        onGoKey={() => {
          setPicked((p) => ({ ...p, route: 'r3' }))
          go('route')
        }}
        onClose={() => go(null)}
      />
    )
  })()

  const cam = (
    <div
      key={layout.id}
      className={cn(
        // A transform-based entrance would override the fitted scale on the first frames.
        'absolute left-0 top-0 origin-top-left animate-[ob-fade_200ms_ease-out_both] motion-reduce:animate-none',
        moving && 'transition-transform duration-[600ms] ease-in-out-strong motion-reduce:transition-none',
        failed && !ready && 'opacity-60',
      )}
      style={{ transform: `translate(${fit.x}px, ${fit.y}px) scale(${fit.scale})` }}
    >
      <MapCanvas
        layout={layout}
        facts={{ ...facts, provider, agentsLocked }}
        lit={lit}
        tracks={progress.tracks}
        hasAlertStep={progress.steps.includes('t3')}
        openTrack={open}
        suggested={suggested}
        locked={locked}
        coach={coach}
        title={title}
        intro={intro === 'playing'}
        pointAt={pointAt}
        onOpen={go}
      />
    </div>
  )

  // Nothing is drawn until the first read lands, so the intro starts from an
  // empty stage rather than a dimmed map.
  const drawn = ready || failed

  const toastNode = toast && (
    <div
      role="status"
      className="pointer-events-none flex h-8 items-center gap-2 whitespace-nowrap rounded-full bg-brand-main-50 pl-2 pr-3 text-xs font-medium text-brand-main-950 shadow-[var(--es-shadow-floating)] animate-in fade-in-0 slide-in-from-top-2 duration-300 ease-out-strong motion-reduce:animate-none"
    >
      <span className="grid size-[18px] place-items-center rounded-full bg-[var(--es-ok)] text-brand-main-950">
        <Check className="size-3" strokeWidth={2.5} />
      </span>
      {toast}
    </div>
  )

  if (docked) {
    return (
      <div ref={rootRef} data-ob-mode="docked" className="relative h-full min-h-0 overflow-hidden bg-brand-main-900">
        <div className="absolute inset-0">{drawn && cam}</div>
        {!layout.title && !railOpen && <div className="absolute left-6 top-5 max-w-md">{title}</div>}
        <div className="absolute right-6 top-5 z-10">{hud}</div>
        {rail}
        {handoff}
        {toastNode && (
          <div
            className="absolute top-4 z-30 flex justify-center"
            style={{ left: railOpen ? RAIL_WIDTH + 24 : 0, right: 0 }}
          >
            {toastNode}
          </div>
        )}
      </div>
    )
  }
  return (
    <div ref={rootRef} data-ob-mode="stacked" className="relative h-full min-h-0 overflow-y-auto overflow-x-hidden bg-brand-main-900">
      {toastNode && <div className="sticky top-3 z-30 flex h-0 justify-center">{toastNode}</div>}
      <div className="flex flex-col gap-4 px-4 pb-8 pt-5">
        {!layout.title && title}
        {hud}
        {/* The coach label sits above the top row of boxes. */}
        <div className="relative mt-3 overflow-clip [overflow-clip-margin:16px]" style={{ height: fit.stageHeight }}>
          {drawn && cam}
        </div>
        {handoff}
        {rail}
      </div>
    </div>
  )
}
