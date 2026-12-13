import { useEffect } from 'react'
import { Link, useSearch } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { useSandboxStatsStream } from '@/hooks/deployments/use-sandbox'
import { type SandboxInstance } from '@/server/sandbox'
import { cn } from '@/lib/utils'
import { CONSOLE_META, CONSOLE_SECONDARY } from './console-panel'
import { LOCALHOST_PREVIEW_HINT, canSuggestPreviewPort, comparePreviewPorts, isLocalPreviewPort, useDetectedPorts } from './ports-tab'
import { ShellIdleWarning } from './shell-idle-warning'
import { autoStopMinutes, idleWords, keptByAgent, phaseLabel, sandboxPhase, sandboxRunCost } from './sandbox-model'
import { phaseIsRunning } from './lifecycle'
import { useSandboxBilled } from './use-sandbox-billed'

export type ShellConnection = 'connected' | 'reconnecting' | 'unreachable' | 'restarting' | 'disconnected' | 'ended' | 'gone'

// Only a shell that needs attention takes a colour or a dot.
const CONNECTION: Record<ShellConnection, { label: string; tone?: string; dot?: string }> = {
  connected: { label: 'connected' },
  reconnecting: { label: 'reconnecting', tone: 'text-warning', dot: 'bg-warning-solid motion-safe:animate-pulse' },
  // Several tries failed in a row, so nothing is claimed about the shell any more.
  unreachable: { label: 'cannot reach the sandbox, still trying', tone: 'text-warning', dot: 'bg-warning-solid motion-safe:animate-pulse' },
  restarting: { label: 'sandbox is starting again', tone: 'text-warning', dot: 'bg-warning-solid motion-safe:animate-pulse' },
  disconnected: { label: 'disconnected', tone: CONSOLE_SECONDARY },
  ended: { label: 'ended', tone: CONSOLE_SECONDARY, dot: 'bg-brand-main-400' },
  gone: { label: 'sandbox is no longer running', tone: 'text-danger', dot: 'bg-danger-solid' },
}

const LINK = 'rounded-sm outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
const DOTTED = 'underline decoration-[var(--es-edge-strong)] decoration-dotted underline-offset-4'

const mib = (bytes: number) => Math.round(bytes / 1048576)
function memory(bytes: number): string {
  const value = mib(bytes)
  return value >= 1024 ? `${(value / 1024).toFixed(value % 1024 === 0 ? 0 : 1)} GiB` : `${value} MiB`
}

function Sep() {
  return <span aria-hidden className="size-0.5 shrink-0 rounded-full bg-brand-main-400" />
}

/** The last few samples as hairline bars; a flat reading leaves a row of dots. */
function Spark({ values }: { values: number[] }) {
  const samples = values.filter(Number.isFinite).slice(-18)
  if (samples.length < 2) return null
  // Readings are percentages. A quiet sandbox stays a row of dots; the
  // scale only stretches once something uses a fifth of the machine.
  const peak = Math.max(20, ...samples)
  return (
    <span aria-hidden className="inline-flex h-3 items-end gap-px">
      {samples.map((value, index) => <span key={index} className="w-px bg-current opacity-70" style={{ height: Math.max(1, 12 * value / peak) }} />)}
    </span>
  )
}

/**
 * The one line under the console: which shell this is and whether it is
 * connected, where it is, what the sandbox is using, and a way into the
 * preview when a server is listening. Meta text on the console's own surface.
 */
export function ConsoleStatusLine({ instance, ordinal, state, resumed, otherShells = 0, onReconnect }: {
  instance: SandboxInstance
  ordinal: number
  state: ShellConnection
  resumed: boolean
  /** Shells still open besides this one, said once this one has ended. */
  otherShells?: number
  onReconnect: () => void
}) {
  const { latestStats, stats, start, stop } = useSandboxStatsStream(instance.sessionId)
  useEffect(() => { start(); return stop }, [start, stop])
  const { data: detected } = useDetectedPorts(instance.sessionId)
  const listening = detected ?? []
  const port = listening
    .filter(item => canSuggestPreviewPort(item.port) && item.protocol?.toLowerCase() !== 'udp')
    .map(item => item.port)
    .sort(comparePreviewPorts)[0]
  const localhost = port !== undefined && isLocalPreviewPort(listening, port)
  const billed = useSandboxBilled()
  const cost = billed ? sandboxRunCost(instance) : undefined
  // A shell cut off with its sandbox says what the sandbox is doing, in the
  // words the header and the rest of the console use.
  const phase = sandboxPhase(instance)
  const connection = state === 'gone' && !phaseIsRunning(phase)
    ? { ...CONNECTION.gone, label: `sandbox is ${phaseLabel(phase).toLowerCase()}` }
    : CONNECTION[state]
  const panel = useSearch({ strict: false, select: (search) => (search as { panel?: string }).panel })
  const autoStop = autoStopMinutes(instance)
  return (
    <footer aria-label="Console status" className={cn('flex min-h-10 max-h-[25dvh] shrink-0 flex-wrap items-center gap-x-3 gap-y-1 overflow-y-auto py-1 wrap-anywhere border-t border-[var(--es-edge)] px-4 text-xs tabular-nums scrollbar-hide', CONSOLE_META)}>
      <span aria-live="polite" className="inline-flex flex-wrap items-center gap-1.5">
        <span className="font-medium text-brand-main-50">Shell {ordinal}</span>
        {connection.dot && <span aria-hidden className={cn('size-1.5 rounded-full', connection.dot)} />}
        <span className={connection.tone}>{connection.label}{state === 'connected' && resumed ? ', resumed' : ''}</span>
      </span>
      {state === 'ended' && otherShells > 0 && <><Sep /><span>{otherShells} other {otherShells === 1 ? 'shell is' : 'shells are'} still running</span></>}
      {(state === 'disconnected' || state === 'reconnecting' || state === 'unreachable') && (
        <button type="button" onClick={onReconnect} className={cn(LINK, 'text-brand-main-50 underline underline-offset-4')}>
          {state === 'disconnected' ? 'reconnect' : 'retry now'}
        </button>
      )}
      <Sep />
      <Link
        to="/deployments/sandboxes/$sandboxId"
        params={{ sandboxId: instance.id }}
        search={{ panel: 'files', files: '/workspace' }}
        className={cn(LINK, '-mx-1.5 inline-flex h-7 items-center gap-1.5 rounded-md px-1.5 font-mono', CONSOLE_SECONDARY, panel === 'files' && 'bg-[var(--es-press)] text-brand-main-50')}
      >
        <Iconify.Icon icon="lucide:folder" className={cn('size-3.5', CONSOLE_META)} />
        <span className={DOTTED}>/workspace</span>
      </Link>
      {latestStats && <>
        <Sep />
        <span className="inline-flex items-center gap-1.5">CPU <span className={CONSOLE_SECONDARY}>{Math.round(latestStats.cpuPercent)}%</span><Spark values={stats.map((sample) => sample.cpuPercent)} /></span>
        <Sep />
        <span className="inline-flex items-center gap-1.5">
          <span><span className={CONSOLE_SECONDARY}>{memory(latestStats.memoryUsage)}</span>{latestStats.memoryLimit > 0 && ` of ${memory(latestStats.memoryLimit)}`}</span>
          <Spark values={stats.map((sample) => sample.memoryPercent)} />
        </span>
      </>}
      {autoStop && <><Sep /><span>stops after <span className={CONSOLE_SECONDARY}>{idleWords(autoStop)}</span> idle</span></>}
      {instance.autoStopInterval === undefined && !instance.autoStopConfigured && !keptByAgent(instance) && <ShellIdleWarning instance={instance} compact />}
      <span className="ml-auto flex min-w-0 flex-wrap items-center gap-x-3 sm:pl-4 empty:hidden">
        {port && (
          <span className="inline-flex items-center gap-1.5">
            {port} is listening
            {localhost && <span title={LOCALHOST_PREVIEW_HINT}>on localhost</span>}
            {panel !== 'preview' && (
              <Link className={cn(LINK, 'text-brand-main-50 underline underline-offset-4')} to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: instance.id }} search={{ panel: 'preview', port }}>
                open preview
              </Link>
            )}
          </span>
        )}
        {port && cost && <Sep />}
        {cost && <span><span className={CONSOLE_SECONDARY}>{cost.value}</span> {cost.label.toLowerCase()}</span>}
      </span>
    </footer>
  )
}
