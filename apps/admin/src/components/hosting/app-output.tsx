import { Link } from '@tanstack/react-router'
import { SkelBlock } from '@everstack/ui/rows'
import { SquareTerminal } from 'lucide-react'
import { useEffect, useState } from 'react'
import { isSandboxRunning } from '@/components/deployments/sandbox/lifecycle'
import type { HistoryRow } from '@/components/deployments/sandbox/log-rows'
import { memoryWords, sandboxSpec } from '@/components/deployments/sandbox/sandbox-model'
import { useSandboxStatsStream } from '@/hooks/deployments/use-sandbox'
import { useSandboxLogHistory } from '@/hooks/deployments/use-sandbox-log-history'
import { replayBlock } from '@/lib/replay-privacy'
import type { Release } from '@/server/sandbox-app'
import type { SandboxLogFilter } from '@/utils/esql/sandbox-logs'
import { AppMark } from './app-card'
import type { AppDetail } from './app-detail'
import { Uses } from './database-links'
import { Retry } from './detail-parts'
import { TrafficChart } from './hosting-summary'
import { excerpt } from './release-summary'
import './app-output.css'

function clock(value: string) {
  const date = new Date(value)
  return Number.isFinite(date.getTime()) ? date.toLocaleTimeString('en-GB', { hour12: false }) : ''
}

// The journal follower marks service output with source=app and the exact
// release id. Do not attribute shell or agent output to a deployment.
export function appLines(rows: HistoryRow[], id: string, releaseId?: string) {
  return rows.filter((row) => row.sandbox_id === id && row.source === 'app' &&
    (!releaseId || row.command === 'release ' + releaseId) &&
    (row.stream === 'stdout' || row.stream === 'stderr')).map((row) => ({
      text: excerpt(row.line, 8192) ?? '[redacted]', error: row.level === 'error' || row.stream === 'stderr', time: row.ts,
    }))
}

function useOutput(detail: AppDetail, release?: Release) {
  const { node, machine, app } = detail
  const running = isSandboxRunning(machine)
  const live = running && !!app.active_release && (!release || release.id === app.active_release)
  const [to] = useState(() => new Date())
  const filter: SandboxLogFilter = [[{ field: 'source', op: '=', value: 'app' }]]
  if (release) filter[0].push({ field: 'command', op: '=', value: 'release ' + release.id })
  // A retired deployment may have last served days ago. The gateway clamps
  // the release window to the instance's actual retention policy.
  const created = release && Date.parse(release.created_at)
  const sinceRelease = created !== undefined && Number.isFinite(created) && created < to.getTime()
  const from = new Date(sinceRelease ? created : to.getTime() - 86_400_000)
  const history = useSandboxLogHistory(node.id, { from, to, filter, active: true, following: live })
  return { ...history, lines: appLines(history.rows, node.id, release?.id), live, sinceRelease }
}

type Output = ReturnType<typeof useOutput>

function EmptyOutput({ output, filtered = false }: { output: Output; filtered?: boolean }) {
  if (output.status === 'error') {
    return <Retry onRetry={output.retry}>Couldn’t load output.</Retry>
  }
  if (output.status !== 'ready') return <div role="status">Loading output…</div>
  if (!output.enabled) return <span>Log history is off for this instance.</span>
  return <span>{filtered ? 'No matching lines.' : output.sinceRelease ? 'No retained output for this release.' : 'No output in the last 24 hours.'}</span>
}

function Older({ output }: { output: Output }) {
  if (!output.hasMore) return null
  return (
    <button type="button" className="hd-link" onClick={output.loadOlder}>
      {output.loadingOlder ? 'Loading…' : output.olderError ? 'Retry older logs' : 'Load older'}
    </button>
  )
}

function WorkerLines({ output, lines }: { output: Output; lines: Output['lines'] }) {
  return lines.length ? lines.map(({ text, error }, index) => (
    <span key={index} className={error ? 'text-danger' : undefined}>{text}</span>
  )) : <EmptyOutput output={output} />
}

export function WorkerReleaseOutput({ detail, release }: { detail: AppDetail; release: Release }) {
  const output = useOutput(detail, release)
  return (
    <section className="hd-section" {...replayBlock}>
      <div className="hd-log hd-terminal hd-box hd-scroll hd-worker-release" tabIndex={0} role="region" aria-label="Runtime output">
        <div><WorkerLines output={output} lines={output.lines} /></div>
      </div>
      {output.hasMore && <div className="hd-meta mt-3"><Older output={output} /></div>}
    </section>
  )
}

export function LatestOutput({ detail }: { detail: AppDetail }) {
  const output = useOutput(detail, detail.current)
  return <RecentLines output={output} />
}

function RecentLines({ output }: { output: Output }) {
  const lines = output.lines.slice(-5)
  if (!lines.length) return null
  return (
    <section {...replayBlock}>
      <h2>{output.live && Date.now() - Date.parse(lines.at(-1)!.time) < 60_000 ? 'Just now' : 'Latest output'}</h2>
      <div className="grid min-w-0 grid-cols-1 gap-3 pt-2 font-mono text-xs">
        {lines.reverse().map(({ text }, index) => <span key={index} className="truncate">{text}</span>)}
      </div>
    </section>
  )
}

export function WorkerPanel({ detail, children }: { detail: AppDetail; children: (lines: string[]) => React.ReactNode }) {
  const output = useOutput(detail, detail.current)
  const lines = output.lines.slice(-5)
  return (
    <>
      <div className="hd-columns">
        <div className="hd-box">
          <div className="flex h-11 min-w-0 items-center gap-2 border-b border-[var(--es-edge)] px-3.5 text-xs text-[var(--hosting-meta)]">
            <SquareTerminal aria-hidden size={13} />{output.live && output.enabled ? 'Live log' : 'Recent output'}
          </div>
          <div className="hd-log hd-terminal" {...replayBlock} role="log" aria-label="Worker output">
            <WorkerLines output={output} lines={lines} />
          </div>
        </div>
        <aside className="hd-rail">
          <Uses detail={detail} />
          <RecentLines output={output} />
        </aside>
      </div>
      {children(lines.map((line) => line.text))}
    </>
  )
}

export function AppLogs({ detail, release }: { detail: AppDetail; release?: Release }) {
  const output = useOutput(detail, release)
  const [search, setSearch] = useState('')
  const [errors, setErrors] = useState(false)
  const needle = search.trim().toLowerCase()
  const lines = output.lines.filter((line) => (!errors || line.error) && (!needle || line.text.toLowerCase().includes(needle))).reverse()
  return (
    <div {...replayBlock}>
      {!release && (
        <div className="mb-3.5 flex min-w-0 flex-wrap items-center gap-2.5">
          <input className="hd-filter" type="search" autoComplete="off" aria-label="Search logs" placeholder="Search logs"
            value={search} onChange={(event) => setSearch(event.target.value)} />
          <button className="hosting-control" type="button" aria-pressed={errors} onClick={() => setErrors(!errors)}>Errors only</button>
        </div>
      )}
      <div className="hd-log hd-scroll hd-box" tabIndex={0} role="region" aria-label="Runtime output">
        {lines.length ? lines.map(({ text, error, time }, index) => (
          <div className="hd-line" key={index}>
            <span>{clock(time)}</span>
            <span className="flex min-w-0 items-center gap-2">
              <AppMark app={detail.node} className="size-3.5" /><span className="truncate max-[700px]:sr-only">{detail.node.name}</span>
            </span>
            <span className={error ? 'whitespace-pre-wrap text-danger' : 'whitespace-pre-wrap'}>{text}</span>
          </div>
        )) : <EmptyOutput output={output} filtered={!!needle || errors} />}
      </div>
      <div className="hd-meta mt-3 flex flex-wrap items-center gap-4">
        <span>{output.sinceRelease ? 'Retained output for this release' : 'Last 24 hours'}</span>
        <Older output={output} />
        <Link className="hd-link ml-auto" to="/deployments/sandboxes/$sandboxId/logs" params={{ sandboxId: detail.node.id }}>
          Sandbox logs
        </Link>
      </div>
    </div>
  )
}

function Series({ name, points, unit, start, end }: {
  name: string; points: number[]; unit: string; start: string; end: string
}) {
  if (points.length < 2 || !points.every((v) => v >= 0 && Number.isFinite(v))) return null
  const max = Math.max(1, Math.ceil(Math.max(...points) * 1.12))
  return (
    <figure className="min-w-0">
      <figcaption className="hd-title">{name}</figcaption>
      <p className="mb-3 font-mono text-xs">{points.at(-1)}{unit}</p>
      <div className="hd-series">
        <div className="hd-meta flex flex-col items-end justify-between"><span>{max}{unit}</span><span>0</span></div>
        <TrafficChart history={points} max={max} />
      </div>
      <div className="hd-meta mt-1 flex justify-between tabular-nums"><span>{clock(start)}</span><span>{clock(end)}</span></div>
    </figure>
  )
}

function MachineLoad({ session, detail }: { session: string; detail: AppDetail }) {
  const { start, stop, stats, latestStats, isStreaming } = useSandboxStatsStream(session)
  const [started, setStarted] = useState(false)
  const [waiting, setWaiting] = useState(false)
  useEffect(() => {
    start()
    setStarted(true)
    return stop
  }, [session, start, stop])
  const { cpu, memoryMb } = sandboxSpec(detail.machine)
  const mb = (value: number) => Math.round(value / 1_048_576)
  const round = (value: number) => Math.round(value * 10) / 10
  const limit = latestStats?.memoryLimit ? mb(latestStats.memoryLimit) : memoryMb
  const valid = latestStats && Number.isFinite(latestStats.cpuPercent) && Number.isFinite(latestStats.memoryUsage)
  const range = { start: stats[0]?.timestamp, end: latestStats?.timestamp ?? '' }
  useEffect(() => {
    if (!isStreaming || valid) return
    const timeout = window.setTimeout(() => setWaiting(true), 10_000)
    return () => window.clearTimeout(timeout)
  }, [isStreaming, valid])
  const reconnect = () => {
    stop()
    setWaiting(false)
    start()
  }
  return (
    <>
      {started && !isStreaming && <Retry onRetry={reconnect}>The live stream stopped.</Retry>}
      {valid ? (
        <>
          <dl className="hd-readings">
            <div><dt>Processor</dt><dd>{round(latestStats.cpuPercent)}% {cpu && <span>of {cpu} vCPU</span>}</dd></div>
            <div><dt>Memory</dt><dd>{mb(latestStats.memoryUsage)} MB {limit && <span>of {memoryWords(limit)}</span>}</dd></div>
            {!!detail.app.targets?.length && <div><dt>Copies</dt><dd>{detail.app.targets.filter((target) => target.ready).length} <span>ready</span></dd></div>}
          </dl>
          <div className="grid gap-11 min-[861px]:grid-cols-2">
            <Series name="Processor" points={stats.map((s) => round(s.cpuPercent))} unit="%" {...range} />
            <Series name="Memory" points={stats.map((s) => mb(s.memoryUsage))} unit=" MB" {...range} />
          </div>
        </>
      ) : waiting && isStreaming ? (
        <Retry onRetry={reconnect}>No readings from this machine yet.</Retry>
      ) : (isStreaming || !started) && (
        <div role="status"><span className="sr-only">Waiting for live readings</span>
          <SkelBlock className="mb-6 h-12 max-w-80" /><SkelBlock className="h-36" />
        </div>
      )}
    </>
  )
}

export function Load({ detail }: { detail: AppDetail }) {
  const { machine } = detail
  if (!isSandboxRunning(machine)) return <div className="hd-empty">Load is available while the machine is running.</div>
  if (machine.backend === 'kubernetes' || !machine.sessionId) return <div className="hd-empty">No live readings for this machine.</div>
  return <MachineLoad key={machine.sessionId} session={machine.sessionId} detail={detail} />
}
