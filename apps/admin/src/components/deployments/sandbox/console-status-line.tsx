import { useEffect } from 'react'
import { Link, useSearch } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import { useSandboxStatsStream } from '@/hooks/deployments/use-sandbox'
import { type SandboxInstance } from '@/server/sandbox'
import { cn } from '@/lib/utils'
import { CONSOLE_META, CONSOLE_SECONDARY } from './console-panel'
import { isLocalOnly, useDetectedPorts } from './ports-tab'
import { ShellIdleWarning } from './shell-idle-warning'
import { autoStopMinutes, costWords, idleWords, keptByAgent, phaseLabel, sandboxPhase } from './sandbox-model'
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
  const listening = detected?.filter(item => item.port > 0 && item.protocol?.toLowerCase() !== 'udp') ?? []
  const port = listening.find(item => !isLocalOnly(item.address))?.port
  // A server bound to localhost can't be previewed; say so instead of offering a link that fails.
  const localPort = port ? undefined : listening.find(item => isLocalOnly(item.address))?.port
  const billed = useSandboxBilled()
  const cost = billed ? costWords(instance.currentComputeCostUsd) : ''
  // A shell cut off with its sandbox says what the sandbox is doing, in the
  // words the header and the rest of the console use.
  const phase = sandboxPhase(instance)
  const connection = state === 'gone' && phase !== 'started'
    ? { ...CONNECTION.gone, label: `sandbox is ${phaseLabel(phase).toLowerCase()}` }
    : CONNECTION[state]
  const panel = useSearch({ strict: false, select: (search) => (search as { panel?: string }).panel })
  const autoStop = autoStopMinutes(instance)
  return (
    <footer aria-label="Console status" className={cn('flex h-10 shrink-0 items-center gap-x-3 overflow-x-auto whitespace-nowrap border-t border-[var(--es-edge)] px-4 text-xs tabular-nums scrollbar-hide', CONSOLE_META)}>
      <span aria-live="polite" className="inline-flex items-center gap-1.5">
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
      {!instance.autoStopInterval && !keptByAgent(instance) && <ShellIdleWarning instance={instance} compact />}
      <span className="ml-auto flex items-center gap-x-3 pl-4">
        {port && (
          <span className="inline-flex items-center gap-1.5">
            {port} is listening
            {panel !== 'preview' && (
              <Link className={cn(LINK, 'text-brand-main-50 underline underline-offset-4')} to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: instance.id }} search={{ panel: 'preview', port }}>
                open preview
              </Link>
            )}
          </span>
        )}
        {localPort && (
          <span title="Only the sandbox can reach it. Start the server on 0.0.0.0 (for example --host 0.0.0.0) to preview it.">
            {localPort} is listening on localhost only
          </span>
        )}
        {(port || localPort) && cost && <Sep />}
        {cost && <span><span className={CONSOLE_SECONDARY}>{cost}</span> since it started</span>}
      </span>
    </footer>
  )
}
