// The drawing: nodes, wires and the track pills, placed from a MapLayout
// and lit from the set of milestones on screen. It is declarative. Motion
// is added on top by the moment engine, which finds these elements by their
// `data-ob` names.
import type { CSSProperties, ReactNode } from 'react'
import {
  AppWindow,
  Bot,
  BotMessageSquare,
  Check,
  KeyRound,
  Lock,
  Mail,
  Plus,
  Terminal,
} from 'lucide-react'
import { Badge } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import {
  AGENT_CONNECTED,
  countLit,
  type MapTrack,
  type TrackId,
} from '@/lib/onboarding-map/progress'
import { ProviderImage } from '@/components/providers/provider-icon'
import type { MapLayout, Rect, WireId } from './layout'

export type RailTarget = TrackId | 'kit'

export interface ProviderRow {
  // The catalog id, for the logo. Empty for the "more providers" row.
  id: string
  name: string
  caption: string
}

// What the map shows beyond lit and unlit: only things the instance or the
// user's own actions in this session produced.
export interface MapFacts {
  host: string
  providers: ProviderRow[]
  // The provider row model calls travel to.
  provider: number
  agentsLocked: boolean
  // The first agent's name, once there is one.
  agentName: string
  // How the connected coding agent names itself.
  agentClient: string
  // The last command run from the rail in this session.
  sandboxLine: string
}

export interface Coach {
  target: 'n-cc' | 'n-app' | 'n-gw' | 'n-sand' | 'n-agent' | `n-p${number}`
  label: string
}

const box = (r: Rect, h = r.h): CSSProperties => ({ left: r.x, top: r.y, width: r.w, height: h })

const NODE =
  'absolute rounded-xl text-left outline-none transition-[box-shadow,background-color,opacity] duration-300 ease-out-strong focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
// Nodes wear the neutral button's face. The control tint is see-through in
// dark, and wires run under the nodes, so it is painted over the page colour.
const NODE_SOLID =
  'bg-brand-main-900 bg-[image:linear-gradient(var(--es-control-bg),var(--es-control-bg))] shadow-[var(--es-shadow-button)] hover:bg-[image:linear-gradient(var(--es-hover),var(--es-hover)),linear-gradient(var(--es-control-bg),var(--es-control-bg))]'
// Not connected yet: a dashed outline, still opaque so no wire shows through.
const NODE_GHOST =
  'bg-brand-main-900 outline-dashed outline-[1.5px] -outline-offset-[1.5px] outline-[var(--es-edge-strong)] hover:outline-brand-main-300'

// The first-visit intro: when each piece arrives, in ms. Callers first, then
// the gateway, the providers it reaches, what hangs below it, the wires
// between them and last the pills to start from.
export const INTRO = {
  title: 0,
  app: 60,
  gw: 180,
  wires: 300,
  provider: 360,
  providerStep: 55,
  below: 560,
  pills: 820,
  pillStep: 60,
  // The intro classes come off after this.
  end: 1400,
} as const

const delay = (ms: number | undefined): CSSProperties | undefined =>
  ms === undefined ? undefined : { animationDelay: `${ms}ms` }

function Dot({ on, className }: { on: boolean; className?: string }) {
  return (
    <span
      aria-hidden
      className={cn(
        'inline-block size-[7px] shrink-0 rounded-full transition-[background-color,box-shadow] duration-300 ease-out-strong',
        on ? 'bg-[var(--es-ok)]' : 'shadow-[inset_0_0_0_1.5px_var(--color-brand-main-450)]',
        className,
      )}
    />
  )
}

function Wire({
  name,
  d,
  lit,
  dashed = false,
  hiddenUntilLit = false,
  strong = false,
  intro,
}: {
  name: WireId
  d: string | undefined
  lit: boolean
  dashed?: boolean
  hiddenUntilLit?: boolean
  strong?: boolean
  // The intro's delay for this wire: a solid wire draws itself in, a dashed
  // one fades. Wires hidden until lit stay hidden.
  intro?: number
}) {
  if (!d) return null
  const play = intro !== undefined && !(hiddenUntilLit && !lit)
  const draw = play && !dashed
  return (
    <path
      data-ob={`w-${name}`}
      d={d}
      fill="none"
      strokeLinecap="round"
      strokeDasharray={dashed ? '5 5' : undefined}
      // Only while drawing in: the moment engine dashes by real length.
      pathLength={draw ? 1 : undefined}
      strokeWidth={lit ? (strong ? 2.5 : 2) : 1.5}
      style={play ? delay(intro) : undefined}
      className={cn(
        'transition-[stroke,opacity] duration-500 ease-out-strong',
        lit ? 'stroke-[var(--es-info)]' : 'stroke-brand-main-600',
        hiddenUntilLit && !lit && 'opacity-0',
        draw && 'ob-draw',
        play && dashed && 'ob-fade',
      )}
    />
  )
}

function Hot({
  track,
  index,
  rect,
  lit,
  selected,
  next,
  locked,
  intro,
  onOpen,
}: {
  track: MapTrack
  index: number
  rect: Rect
  lit: ReadonlySet<string>
  selected: boolean
  next: boolean
  locked: boolean
  intro?: number
  onOpen: () => void
}) {
  const n = countLit(track.steps, lit)
  const done = n === track.steps.length
  return (
    <button
      type="button"
      data-ob={`hot-${track.id}`}
      onClick={onOpen}
      aria-pressed={selected}
      style={{ left: rect.x, top: rect.y, height: rect.h, width: rect.w || undefined, ...delay(intro) }}
      className={cn(
        intro !== undefined && 'ob-pop',
        'absolute inline-flex items-center gap-1.5 whitespace-nowrap rounded-full pl-1 pr-2.5 text-xs font-medium outline-none transition-[background-color,color,box-shadow,transform] duration-200 ease-out-strong active:scale-[0.97] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] motion-reduce:active:scale-100',
        selected
          ? 'bg-brand-main-900 bg-[image:linear-gradient(var(--es-press),var(--es-press))] text-brand-main-50 shadow-[var(--es-selected-shadow)]'
          : // Paint the translucent tint over the page colour to cover the wires.
            'bg-brand-main-900 bg-[image:linear-gradient(var(--es-control-bg),var(--es-control-bg))] text-brand-main-200 shadow-[var(--es-shadow-control)] hover:bg-[image:linear-gradient(var(--es-hover),var(--es-hover))] hover:text-brand-main-50',
      )}
    >
      <span
        className={cn(
          'grid size-5 shrink-0 place-items-center rounded-full text-[11px] font-semibold',
          done
            ? 'bg-[var(--es-ok)] text-brand-main-950'
            : 'bg-[var(--es-press)]',
        )}
      >
        {locked ? <Lock className="size-3" /> : done ? <Check className="size-3" strokeWidth={2.5} /> : index + 1}
      </span>
      <span className="truncate">{track.name}</span>
      {selected && <Check aria-hidden className="size-3 shrink-0" />}
      <span aria-hidden className="ml-auto flex gap-[3px] pl-1">
        {track.steps.map((id) => (
          <i
            key={id}
            className={cn(
              'size-[5px] rounded-full transition-[background-color,opacity] duration-300 ease-out-strong',
              lit.has(id) ? 'bg-[var(--es-ok)]' : 'bg-current opacity-25',
            )}
          />
        ))}
      </span>
      <span className="sr-only">
        {n} of {track.steps.length} done
      </span>
      {next && (
        <span
          aria-hidden
          className="ob-ring pointer-events-none absolute -inset-[3px] rounded-full shadow-[0_0_0_1.5px_var(--es-info)]"
        />
      )}
    </button>
  )
}

// The first visit's pointer at the pill to begin with. It sits above the
// pill, or below it on the tall drawing's bottom row.
function StartHere({ rect, below, onOpen }: { rect: Rect; below: boolean; onOpen: () => void }) {
  return (
    <button
      type="button"
      data-ob="start-here"
      onClick={onOpen}
      style={{ left: rect.x, top: below ? rect.y + rect.h + 8 : rect.y - 33 }}
      className="ob-start absolute z-10 inline-flex h-6 items-center whitespace-nowrap rounded-full bg-brand-main-50 px-2.5 text-xs font-semibold text-brand-main-950 shadow-[var(--es-shadow-floating)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
    >
      Start here
      <span
        aria-hidden
        className={cn(
          'absolute left-[12px] size-2 rotate-45 bg-brand-main-50',
          below ? '-top-1' : '-bottom-1',
        )}
      />
    </button>
  )
}

export function MapCanvas({
  layout,
  facts,
  lit,
  tracks,
  hasAlertStep,
  openTrack,
  suggested,
  locked,
  coach,
  title,
  intro = false,
  pointAt = null,
  onOpen,
}: {
  layout: MapLayout
  facts: MapFacts
  lit: ReadonlySet<string>
  tracks: MapTrack[]
  // The edition has the error-alert step.
  hasAlertStep: boolean
  openTrack: RailTarget | null
  suggested: TrackId | null
  locked: ReadonlySet<TrackId>
  coach: Coach | null
  title: ReactNode
  // Play the first-visit intro.
  intro?: boolean
  // The pill the "Start here" pointer marks.
  pointAt?: TrackId | null
  onOpen: (target: RailTarget) => void
}) {
  // The intro's delay for a piece, or nothing once it has played.
  const at = (ms: number) => (intro ? ms : undefined)
  const enter = intro ? 'ob-in' : undefined
  const tall = layout.id === 'tall'
  const D = (id: string) => lit.has(id)
  const connected = D(AGENT_CONNECTED)
  const showAgentNode = connected || D('r1') || D('r2')
  const app = tall && !showAgentNode ? { ...layout.app, x: 0, w: layout.width } : layout.app
  const modelCalls = D('r1') || D('r2') || D('a2')
  const sandOpen = D('s1')
  const sandH = sandOpen ? layout.sandOpenH : layout.sand.h
  const agentsLocked = facts.agentsLocked && !D('a1')

  const coachRect = (() => {
    if (!coach) return null
    const t = coach.target
    if (t === 'n-cc') return layout.cc
    if (t === 'n-app') return app
    if (t === 'n-gw') return layout.gw
    if (t === 'n-sand') return { ...layout.sand, h: sandH }
    if (t === 'n-agent') return layout.agent
    return layout.providers[Number(t.slice(3))] ?? layout.providers.find(Boolean) ?? null
  })()
  const coachBelow = coach?.target === 'n-sand' || coach?.target === 'n-agent'

  const gatewayRows = [
    { label: tall ? 'Routing' : 'Routing model calls', on: D('r1') || D('r2') },
    { label: tall ? 'Traces' : 'Receiving traces', on: D('t1') },
    ...(hasAlertStep ? [{ label: tall ? 'Alerts' : 'Error alerts by email', on: D('t3') }] : []),
  ]

  return (
    <div
      data-ob="cam-inner"
      className="relative text-sm leading-snug text-brand-main-50"
      style={{ width: layout.width, height: layout.height }}
    >
      <svg
        aria-hidden
        className="pointer-events-none absolute inset-0 overflow-visible"
        width={layout.width}
        height={layout.height}
      >
        <Wire name="route" d={layout.wires.route} lit={D('r2')} strong intro={at(INTRO.wires)} />
        <Wire name="trace" d={layout.wires.trace} lit={D('t1')} dashed intro={at(INTRO.wires + 80)} />
        {layout.providers.map((r, i) =>
          r ? (
            <Wire
              key={i}
              name={`p${i}`}
              d={layout.wires[`p${i}`]}
              lit={modelCalls && i === facts.provider}
              intro={at(INTRO.provider + 80 + i * INTRO.providerStep)}
            />
          ) : null,
        )}
        <Wire name="sand" d={layout.wires.sand} lit={D('s1')} intro={at(INTRO.below - 80)} />
        <Wire name="agent" d={layout.wires.agent} lit={D('a1')} intro={at(INTRO.below - 40)} />
        <Wire name="hook" d={layout.wires.hook} lit={D('a3')} hiddenUntilLit />
        <Wire name="mcp" d={layout.wires.mcp} lit={connected} hiddenUntilLit />
        <path data-ob="w-out" d={layout.wires.out} fill="none" stroke="none" />
        <g data-ob="packets" />
      </svg>

      {layout.title && (
        <div className={cn('absolute', enter)} style={{ ...box(layout.title), ...delay(at(INTRO.title)) }}>
          {title}
        </div>
      )}

      {showAgentNode && (
        <button
          type="button"
          data-ob="n-cc"
          onClick={() => onOpen('kit')}
          style={{ ...box(layout.cc), ...delay(at(INTRO.app)) }}
          className={cn(enter, NODE, connected ? NODE_SOLID : NODE_GHOST, tall ? 'px-3 py-2' : 'px-3.5 py-2.5')}
        >
          <span className="flex items-center gap-2 font-semibold">
            <BotMessageSquare className={cn('size-4 shrink-0', !connected && 'text-brand-main-300')} />
            <span className={cn('truncate', !connected && 'text-brand-main-200')}>
              {connected ? facts.agentClient : 'Your coding agent'}
            </span>
            {connected && !tall && (
              <Badge variant="success" className="ml-auto shrink-0">
                MCP
              </Badge>
            )}
          </span>
          <span className="mt-0.5 block truncate text-xs text-brand-main-400">
            {connected ? 'Connected over MCP' : tall ? 'One prompt sets it up' : 'Set up the rest in one prompt'}
          </span>
        </button>
      )}

      <button
        type="button"
        data-ob="n-app"
        onClick={() => onOpen('route')}
        style={{ ...box(app), ...delay(at(INTRO.app)) }}
        className={cn(enter, NODE, NODE_SOLID, tall ? 'px-3 py-2' : 'p-3.5')}
      >
        <span className="flex items-center gap-2 font-semibold">
          <AppWindow className="size-4 shrink-0" />
          <span className="truncate">Your app</span>
          {(D('r2') || D('t1')) && (
            <Badge variant="success" className="ml-auto shrink-0">
              {D('t1') ? 'Traced' : 'Live'}
            </Badge>
          )}
        </span>
        <span className={cn('block truncate text-xs text-brand-main-400', tall ? 'mt-0.5' : 'mt-1.5')}>
          {tall && showAgentNode
            ? D('r2') ? 'Using the gateway' : 'Calls a model'
            : D('r2') ? 'Calling through your gateway' : 'Calls a model today, or will'}
        </span>
        {!tall && (
          <span className="mt-2 block truncate rounded-md bg-brand-main-800 px-2 py-1 font-mono text-xs text-brand-main-100">
            base_url = {facts.host}/v1
          </span>
        )}
      </button>

      <button
        type="button"
        data-ob="n-gw"
        onClick={() => onOpen('route')}
        style={{ ...box(layout.gw), ...delay(at(INTRO.gw)) }}
        className={cn(enter, NODE, NODE_SOLID, tall ? 'px-3.5 py-3' : 'p-4')}
      >
        <span className="flex items-center gap-2">
          <span className="font-head text-base font-semibold">Your gateway</span>
          <span className="ml-auto min-w-0 truncate text-xs text-brand-main-400">{facts.host}</span>
        </span>
        <span className={cn(tall ? 'mt-3 flex flex-wrap gap-x-4 gap-y-1' : 'mt-3.5 grid gap-2.5')}>
          <span className="flex items-center gap-2.5 text-brand-main-100">
            <Dot on />
            {tall ? 'Running' : 'Gateway running'}
          </span>
          {gatewayRows.map((row) => (
            <span
              key={row.label}
              className={cn(
                'flex items-center gap-2.5 transition-colors duration-300 ease-out-strong',
                row.on ? 'text-brand-main-100' : 'text-brand-main-400',
              )}
            >
              <Dot on={row.on} />
              {row.label}
            </span>
          ))}
        </span>
      </button>

      {layout.providers.map((r, i) => {
        const p = facts.providers[i]
        if (!r || !p) return null
        return (
          <button
            key={i}
            type="button"
            data-ob={`n-p${i}`}
            onClick={() => onOpen('route')}
            style={{ ...box(r), ...delay(at(INTRO.provider + i * INTRO.providerStep)) }}
            className={cn(enter, NODE, NODE_SOLID, 'flex items-center rounded-lg', tall ? 'gap-1.5 px-2' : 'gap-2.5 px-3')}
          >
            {p.id ? (
              <span className="grid size-[22px] shrink-0 place-items-center">
                <ProviderImage providerName={p.id} isActive={false} size="sm" />
              </span>
            ) : (
              !tall && (
                <span className="grid size-[22px] shrink-0 place-items-center rounded-md bg-brand-main-800 text-brand-main-100">
                  <Plus className="size-3.5" />
                </span>
              )
            )}
            <span className={cn('truncate', tall && 'text-xs')}>{p.name}</span>
            {p.caption && !tall && (
              <span className="ml-auto shrink-0 text-xs text-brand-main-400">{p.caption}</span>
            )}
          </button>
        )
      })}

      <button
        type="button"
        data-ob="n-sand"
        onClick={() => onOpen('sand')}
        style={{ ...box(layout.sand, sandH), ...delay(at(INTRO.below)) }}
        className={cn(enter, NODE, NODE_SOLID, 'overflow-hidden', tall ? 'px-3 py-2' : 'px-3.5 py-3')}
      >
        <span className="flex items-center gap-2 font-semibold">
          <Terminal className="size-4 shrink-0" />
          Sandboxes
          {sandOpen && (
            <Badge variant="success" className="ml-auto shrink-0">
              {tall ? 'On' : 'Running'}
            </Badge>
          )}
        </span>
        {sandOpen ? (
          <span
            className={cn(
              'mt-2 block overflow-hidden whitespace-pre rounded-md bg-brand-main-800 px-2 py-1.5 font-mono text-xs leading-relaxed text-brand-main-100',
              tall ? 'h-7' : 'h-[46px]',
            )}
          >
            {D('s2')
              ? `${tall ? '' : 'ready\n'}$ ${facts.sandboxLine || (tall ? 'command ran' : 'first command ran')}`
              : 'ready\n$ '}
          </span>
        ) : (
          <span className="mt-1 block truncate text-xs text-brand-main-400">{tall ? 'A Linux machine' : 'A Linux machine in seconds'}</span>
        )}
      </button>

      <button
        type="button"
        data-ob="n-agent"
        onClick={() => onOpen('agent')}
        style={{ ...box(layout.agent), ...delay(at(INTRO.below + 60)) }}
        className={cn(enter, NODE, NODE_SOLID, tall ? 'px-3 py-2' : 'px-3.5 py-3')}
      >
        <span className={cn('flex items-center gap-2 font-semibold', agentsLocked && 'text-brand-main-400')}>
          {agentsLocked ? <Lock className="size-4 shrink-0" /> : <Bot className="size-4 shrink-0" />}
          Agents
          <span className="ml-auto flex gap-1">
            {/* The small drawing has no webhook wire, and room for one badge. */}
            {D('a3') && tall ? (
              <Badge variant="success">Webhook</Badge>
            ) : (
              D('a2') && <Badge variant="success">Ran</Badge>
            )}
          </span>
        </span>
        <span className="mt-1 block truncate text-xs text-brand-main-400">
          {agentsLocked
            ? 'Needs your model key'
            : D('a1')
              ? facts.agentName || 'Your first agent'
              : 'Ready to build'}
        </span>
      </button>

      {layout.hookChip && D('a3') && (
        <span
          className="absolute font-mono text-xs text-brand-main-400"
          style={{ left: layout.hookChip.x, top: layout.hookChip.y }}
        >
          POST from your tools
        </span>
      )}

      {/* Under the pills: a pill beside a watched node stays on top. */}
      {coach && coachRect && (
        <div
          aria-hidden
          className="pointer-events-none absolute"
          style={{
            left: coachRect.x - 5,
            top: coachRect.y - 5,
            width: coachRect.w + 10,
            height: coachRect.h + 10,
          }}
        >
          <span className="ob-coach absolute inset-0 rounded-[17px] shadow-[0_0_0_1.5px_var(--es-info)]" />
          <span
            className={cn(
              'absolute left-2.5 inline-flex h-[22px] items-center whitespace-nowrap rounded-full bg-brand-main-50 px-2.5 text-[11px] font-medium text-brand-main-950',
              coachBelow ? '-bottom-[11px]' : '-top-[11px]',
            )}
          >
            {coach.label}
          </span>
        </div>
      )}

      {tracks.map((t, i) => (
        <Hot
          key={t.id}
          track={t}
          index={i}
          rect={layout.hots[t.id]}
          lit={lit}
          selected={openTrack === t.id}
          next={suggested === t.id && openTrack === null}
          locked={locked.has(t.id)}
          intro={at(INTRO.pills + i * INTRO.pillStep)}
          onOpen={() => onOpen(t.id)}
        />
      ))}

      {pointAt && (
        <StartHere
          rect={layout.hots[pointAt]}
          below={tall && layout.hots[pointAt].y > layout.hots.route.y}
          onOpen={() => onOpen(pointAt)}
        />
      )}

      {/* Transient marks from the moment engine land here. */}
      <div data-ob="fx" aria-hidden className="pointer-events-none absolute inset-0" />
      <i data-ob="outside" data-x={layout.outside.x} data-y={layout.outside.y} hidden />
      <i data-ob="away" data-x={layout.away.x} data-y={layout.away.y} hidden />
      <span
        data-ob="tpl-key"
        hidden
        className="absolute z-10 grid size-7 place-items-center rounded-full bg-brand-main-50 text-brand-main-950"
      >
        <KeyRound className="size-4" />
      </span>
      <span
        data-ob="tpl-mail"
        hidden
        className="absolute z-10 grid size-7 place-items-center rounded-full bg-brand-main-50 text-brand-main-950"
      >
        <Mail className="size-4" />
      </span>
    </div>
  )
}
