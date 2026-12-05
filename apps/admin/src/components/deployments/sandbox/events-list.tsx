import { useEffect, useMemo } from 'react'
import {
    Check, Clock, FileText, GitBranch, Globe, Play, Power, SquareTerminal, Terminal, TriangleAlert, Webhook,
    type LucideIcon,
} from 'lucide-react'
import { useSandboxEvents } from '@/hooks/deployments/use-sandbox'
import { normalizeEvent, useSandboxEventsStream, type SandboxEvent } from './events-tab'

// "What happened": the sandbox's events, newest first. History comes from
// the list endpoint (which also gives the all-time count); new events arrive
// over the SSE stream and merge in by id.

const HISTORY_LIMIT = 200

type Tone = 'action' | 'data' | 'plain' | 'bad'

const TONE: Record<Tone, { icon: string; bar: string }> = {
    action: { icon: 'bg-warning-surface text-warning', bar: 'bg-warning-solid' },
    data: { icon: 'bg-success-surface text-success', bar: 'bg-success-solid' },
    plain: { icon: 'bg-[var(--es-control-bg)] text-brand-main-300', bar: 'bg-brand-main-500' },
    bad: { icon: 'bg-danger-surface text-danger', bar: 'bg-danger-solid' },
}

const FALLBACK_LABELS: Record<string, string> = {
    created: 'Sandbox created',
    ready: 'Sandbox ready',
    'exec.start': 'Command started',
    'exec.done': 'Command finished',
    'shell.open': 'Shell opened',
    'shell.close': 'Shell closed',
    'file.write': 'File written',
    'file.read': 'File read',
    'port.expose': 'Port exposed',
    'port.unexpose': 'Port closed',
    'cron.trigger': 'Cron ran',
    'webhook.trigger': 'Webhook called',
    'idle.warning': 'Idle warning',
    'sandbox.stopped': 'Sandbox stopped',
    'sandbox.revived': 'Sandbox started again',
    error: 'Error',
}

function iconFor(type: string): LucideIcon {
    if (type.startsWith('exec.')) return Terminal
    if (type.startsWith('shell.')) return SquareTerminal
    if (type.startsWith('file.')) return FileText
    if (type.startsWith('git.')) return GitBranch
    if (type.startsWith('port.')) return Globe
    if (type === 'cron.trigger') return Clock
    if (type === 'webhook.trigger') return Webhook
    if (type === 'ready' || type === 'created') return Check
    if (type.startsWith('sandbox.') || type.startsWith('destroy')) return Power
    if (type === 'idle.warning' || type === 'error') return TriangleAlert
    return Play
}

export function isFailure(event: SandboxEvent): boolean {
    const meta = event.metadata as { error?: unknown } | undefined
    return event.type === 'error' || event.type.endsWith('.fail') || !!meta?.error || /failed/i.test(event.message)
}

function toneFor(event: SandboxEvent): Tone {
    if (isFailure(event)) return 'bad'
    const t = event.type
    if (t.startsWith('exec.') || t === 'cron.trigger' || t === 'webhook.trigger' || t.startsWith('port.')) return 'action'
    if (t.startsWith('file.') || t.startsWith('git.')) return 'data'
    return 'plain'
}

export function eventLabel(event: SandboxEvent): string {
    return event.message.trim() || FALLBACK_LABELS[event.type] || event.type
}

function formatDuration(ms: number): string {
    if (ms < 1000) return `${Math.round(ms)} ms`
    if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`
    const m = Math.floor(ms / 60_000)
    return `${m} min ${Math.round((ms % 60_000) / 1000)} s`
}

function formatTime(ts: string): string {
    const d = new Date(ts)
    if (Number.isNaN(d.getTime())) return '--'
    const sameDay = d.toDateString() === new Date().toDateString()
    const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', second: '2-digit', hour12: false })
    return sameDay ? time : `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })} ${time}`
}

export function useActivityEvents(sandboxId: string | undefined) {
    const history = useSandboxEvents(sandboxId, { limit: HISTORY_LIMIT })
    const stream = useSandboxEventsStream(sandboxId)
    const { start, stop } = stream
    useEffect(() => {
        if (sandboxId) start()
        return () => stop()
    }, [sandboxId, start, stop])

    // The stream replays the sandbox's oldest events before it reaches new
    // ones, so only events at or after the newest fetched one are taken from
    // it; the list (polled) covers everything older.
    const fresh = useMemo(() => {
        const fetched = history.data?.events
        if (!fetched) return []
        const ids = new Set(fetched.map((e) => e.id))
        const newest = Math.max(0, ...fetched.map((e) => Date.parse(e.createdAt) || 0))
        return stream.events.filter((e) => !ids.has(e.id) && Date.parse(e.timestamp) >= newest)
    }, [history.data, stream.events])

    const events = useMemo(() => {
        const byId = new Map<string, SandboxEvent>()
        const add = (e: SandboxEvent | null) => {
            if (e && e.type !== 'usage.metered') byId.set(e.id || `${e.timestamp}-${e.type}`, e)
        }
        for (const raw of history.data?.events ?? []) add(normalizeEvent(raw as unknown as Record<string, unknown>))
        for (const e of fresh) add(e)
        return Array.from(byId.values()).sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp))
    }, [history.data, fresh])

    // The list's total counts everything stored; fresh streamed events are
    // newer than the last fetch and not in it yet.
    const total = history.data ? history.data.totalCount + fresh.length : events.length

    return { events, total, isLoading: history.isLoading, error: history.error, isLive: stream.isStreaming }
}

export function EventsList({ events, isLoading, error }: {
    events: SandboxEvent[]
    isLoading: boolean
    error: Error | null
}) {
    const longest = useMemo(() => Math.max(0, ...events.map((e) => e.durationMs ?? 0)), [events])

    return (
        <section aria-labelledby="activity-events">
            <div className="grid h-9 grid-cols-[24px_minmax(0,1fr)_72px] items-end gap-x-3 px-4 pb-1.5 text-xs text-brand-main-400 sm:grid-cols-[24px_minmax(0,1fr)_160px_110px]">
                <span />
                <h2 id="activity-events" className="font-medium text-brand-main-200">What happened</h2>
                <span className="hidden sm:block">Took</span>
                <span className="text-right">At</span>
            </div>
            {isLoading && events.length === 0 ? (
                <p className="border-t border-[var(--es-edge)] px-4 py-6 text-[13px] text-brand-main-400">Loading events…</p>
            ) : error && events.length === 0 ? (
                <p className="border-t border-[var(--es-edge)] px-4 py-6 text-[13px] text-danger">Couldn’t load events: {error.message}</p>
            ) : events.length === 0 ? (
                <p className="border-t border-[var(--es-edge)] px-4 py-6 text-[13px] text-brand-main-400">
                    Nothing has happened yet. Commands, file changes, ports and runs show up here as they happen.
                </p>
            ) : (
                <ol className="border-t border-[var(--es-edge)]">
                    {events.map((event) => (
                        <EventRow key={event.id || `${event.timestamp}-${event.type}`} event={event} longest={longest} />
                    ))}
                </ol>
            )}
        </section>
    )
}

function EventRow({ event, longest }: { event: SandboxEvent; longest: number }) {
    const tone = TONE[toneFor(event)]
    const Icon = iconFor(event.type)
    const ms = event.durationMs ?? 0
    // Bars share one scale so the slow steps stand out; 120px is the longest.
    const width = ms > 0 && longest > 0 ? Math.max(4, Math.round((ms / longest) * 120)) : 0
    const failed = toneFor(event) === 'bad'
    const meta = event.metadata as { error?: unknown } | undefined
    const detail = typeof meta?.error === 'string' ? meta.error : undefined

    return (
        <li className="grid min-h-9 grid-cols-[24px_minmax(0,1fr)_72px] items-center gap-x-3 border-b border-[var(--es-edge)] px-4 py-1.5 sm:grid-cols-[24px_minmax(0,1fr)_160px_110px]">
            <span className={`grid size-6 place-items-center rounded-md ${tone.icon}`} aria-hidden="true">
                <Icon className="size-3.5" />
            </span>
            <span className="min-w-0">
                <span className={`block truncate text-[13px] ${failed ? 'text-danger' : 'text-brand-main-100'}`}>{eventLabel(event)}</span>
                {detail && <span className="block truncate font-mono text-xs text-brand-main-400" title={detail}>{detail}</span>}
            </span>
            <span className="hidden items-center gap-2 text-xs tabular-nums text-brand-main-400 sm:flex">
                {width > 0 && (
                    <>
                        <span className={`h-2.5 shrink-0 rounded-sm ${tone.bar}`} style={{ width }} aria-hidden="true" />
                        {formatDuration(ms)}
                    </>
                )}
            </span>
            <time dateTime={event.timestamp} className="text-right font-mono text-xs tabular-nums text-brand-main-400">
                {formatTime(event.timestamp)}
            </time>
        </li>
    )
}
