import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useEffect, useId, useMemo, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Search, ShieldCheck, ShieldOff, Globe, ArrowDownToLine, SearchX } from 'lucide-react'
import { useEgressPolicy, useSandboxStatsStream, useSandboxTraffic, useLifetimeIngress } from '@/hooks/deployments/use-sandbox'
import { useAgent } from '@/hooks/deployments/use-agents'
import type { EgressPolicy, NetworkHours, SandboxTrafficRow } from '@/server/sandbox'
import { useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'
import { relative } from './activity-view'
import { NetworkChart } from './network-chart'
import { PortsSection } from './ports-tab'

const { Popover, PopoverContent, PopoverTrigger } = ui

// Network for one sandbox: the rule it runs under, the ports it serves, the requests that came in
// through its exposed ports, the hosts it reached out to, and the bytes it
// has moved. Counts come from the gateway, saved every few seconds.

export function NetworkView() {
    const { activeSandboxId, activeSessionId, instances } = useSandboxContext()
    const instance = instances.find((item) => item.id === activeSandboxId)
    const policy = useEgressPolicy(activeSandboxId)
    const [hours, setHours] = useState<NetworkHours>(1)
    const [selection, setSelection] = useState<{ id: string; bucket: string; end: string }>()
    const selected = selection?.id === activeSandboxId ? selection : undefined
    const traffic = useSandboxTraffic(activeSandboxId, hours, selected && { bucket: selected.bucket, end: selected.end })
    const inbound = useMemo(() => byTarget(traffic.data?.traffic, 'in'), [traffic.data])
    const outbound = useMemo(() => byTarget(traffic.data?.traffic, 'out'), [traffic.data])
    // A stopped sandbox keeps its session id; only stream while it runs.
    const running = !!instance && isSandboxRunning(instance)
    const statsSession = running && instance?.backend !== 'kubernetes' ? activeSessionId : undefined

    const { latestStats, isStreaming, start, stop } = useSandboxStatsStream(statsSession)
    useEffect(() => {
        if (statsSession) start()
        return () => stop()
    }, [statsSession]) // eslint-disable-line react-hooks/exhaustive-deps

    return (
        <div className="flex h-full min-h-0 flex-col">
            <RuleLine
                policy={policy.data}
                isLoading={policy.isLoading}
                error={policy.error}
                agentId={instance?.agentId}
            />
            <div className="min-h-0 flex-1 overflow-auto">
                <NetworkChart hours={hours} data={traffic.data} error={traffic.error} selected={selected?.bucket}
                    onRange={(next) => { setHours(next); setSelection(undefined) }}
                    onSelect={(bucket) => setSelection(bucket && activeSandboxId && traffic.data
                        ? { id: activeSandboxId, bucket, end: traffic.data.end } : undefined)}
                />
                <PortsSection />
                <TrafficSection title="Coming in" targetLabel="Port" rows={inbound} kind="in">
                    {traffic.error && !traffic.data ? (
                        <Note tone="bad">Couldn’t load requests: {traffic.error.message}</Note>
                    ) : traffic.isLoading ? (
                        <Note>Loading…</Note>
                    ) : (
                        <ListEmpty compact icon={ArrowDownToLine} title="No incoming traffic">
                            No SSH connections or exposed-port requests recorded in this interval.
                        </ListEmpty>
                    )}
                </TrafficSection>
                <TrafficSection title="Outbound DNS" targetLabel="Host" rows={outbound} kind="out">
                    {traffic.error && !traffic.data ? <Note tone="bad">DNS history unavailable.</Note>
                        : traffic.isLoading ? <Note>Loading…</Note>
                        : <ListEmpty compact icon={Globe} title="No DNS activity">No DNS decisions recorded in this interval.</ListEmpty>}
                </TrafficSection>
                <p className="px-4 py-2 text-xs text-brand-main-400">DNS decisions cover lookups through the Firecracker resolver. Direct IP connections bypass DNS.</p>
                <LifetimeIngress sandboxId={activeSandboxId} />
                {traffic.data?.truncated && <Note>Showing the most active targets in this interval.</Note>}
            </div>
            <div className="flex h-9 shrink-0 items-center gap-2 border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-400">
                <span>Traffic since it started</span>
                <span className="flex-1" />
                {latestStats ? (
                    <>
                        {isStreaming && <span className="size-1.5 rounded-full bg-success-solid" aria-hidden="true" />}
                        <span>
                            <b className="font-medium tabular-nums text-brand-main-100">{formatBytes(latestStats.networkRxBytes ?? 0)}</b> in
                        </span>
                        <span aria-hidden="true">·</span>
                        <span>
                            <b className="font-medium tabular-nums text-brand-main-100">{formatBytes(latestStats.networkTxBytes ?? 0)}</b> out
                        </span>
                    </>
                ) : (
                    <span>{statsSession ? 'Waiting for the first reading…' : instance?.backend === 'kubernetes' ? 'Network counters unavailable' : 'Shown while the sandbox runs'}</span>
                )}
            </div>
        </div>
    )
}

function LifetimeIngress({ sandboxId }: { sandboxId?: string }) {
    const [open, setOpen] = useState(false)
    const query = useLifetimeIngress(open ? sandboxId : undefined)
    return (
        <details className="border-t border-[var(--es-edge)]" onToggle={e => setOpen(e.currentTarget.open)}>
            <summary className="cursor-pointer px-4 py-2 text-xs text-brand-main-300">Lifetime ingress totals</summary>
            {open && <TrafficSection title="Lifetime ingress" targetLabel="Port" kind="in" rows={byTarget(query.data, 'in')}>
                {query.isLoading ? <Note>Loading…</Note> : query.error ? <Note tone="bad">Couldn’t load lifetime totals.</Note>
                    : <ListEmpty compact icon={ArrowDownToLine} title="No ingress">Incoming requests appear here when a client connects.</ListEmpty>}
            </TrafficSection>}
        </details>
    )
}

// ─── Rule line ──────────────────────────────────────────────────────

function RuleLine({ policy, isLoading, error, agentId }: {
    policy: EgressPolicy | undefined
    isLoading: boolean
    error: Error | null
    agentId: string | undefined
}) {
    const agent = useAgent(agentId ?? '')
    const agentName = agent.data?.name || 'its agent'

    let icon = <ShieldCheck className="size-3.5" />
    let lead: ReactNode
    let detail: string
    if (isLoading) {
        lead = <span className="inline-block h-3.5 w-28 rounded bg-[var(--es-skel)] align-middle" />
        detail = ''
    } else if (!policy) {
        // A failed background refresh keeps the last good rule on screen.
        const status = (error as { status?: number } | null)?.status
        icon = <ShieldOff className="size-3.5" />
        lead = 'Network rule unavailable'
        detail = status === 403
            ? 'Sandbox details are hidden while data retention is on for this organization.'
            : status === 404
                ? 'This sandbox was not found.'
                : "Couldn't load this sandbox's network rule. Reload to try again."
    } else if (policy.mode === 'deny') {
        icon = <ShieldOff className="size-3.5" />
        lead = 'No internet'
        detail = 'Every outbound connection is blocked.'
    } else if (policy.mode === 'whitelist') {
        const count = policy.allowedHosts.length
        lead = count === 0
            ? 'No hosts allowed'
            : <>Only <HostsPopover hosts={policy.allowedHosts} agentId={agentId} /></>
        detail = count === 0 ? 'Every outbound connection is blocked.' : 'Everything else is blocked.'
    } else {
        icon = <Globe className="size-3.5" />
        lead = 'Open internet'
        detail = 'It can reach any host.'
    }

    const owner = isLoading || !policy ? null : agentId && !agent.isError ? (
        <>
            Set by{' '}
            <Link
                to="/deployments/agents/$agentId/settings"
                params={{ agentId }}
                className="text-brand-main-200 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50"
            >
                {agentName}
            </Link>
            , which owns this sandbox.
        </>
    ) : (
        'Set when the sandbox was created.'
    )

    return (
        <div className="flex min-h-12 shrink-0 flex-wrap items-center gap-x-2.5 gap-y-1 border-b border-[var(--es-edge)] px-4 py-2.5">
            <span className="grid size-6 shrink-0 place-items-center rounded-md bg-[var(--es-control-bg)] text-brand-main-300">
                {icon}
            </span>
            <span className="text-sm font-medium text-brand-main-50">{lead}</span>
            <span className="text-[13px] text-brand-main-400">
                {detail}{owner && detail ? ' ' : ''}{owner}
            </span>
        </div>
    )
}

// ─── Hosts popover ──────────────────────────────────────────────────

function HostsPopover({ hosts, agentId }: { hosts: string[]; agentId: string | undefined }) {
    const [query, setQuery] = useState('')
    // Wildcards first: they cover the most ground.
    const sorted = useMemo(() => {
        const wild = hosts.filter(isWildcard).sort()
        const exact = hosts.filter((h) => !isWildcard(h)).sort()
        return [...wild, ...exact]
    }, [hosts])
    const q = query.trim().toLowerCase()
    const shown = q ? sorted.filter((h) => h.toLowerCase().includes(q)) : sorted
    const wildCount = sorted.filter(isWildcard).length
    const label = `${hosts.length} ${hosts.length === 1 ? 'host' : 'hosts'}`

    return (
        <Popover onOpenChange={(open) => { if (!open) setQuery('') }}>
            <PopoverTrigger asChild>
                <button
                    type="button"
                    className="rounded-sm underline decoration-dashed decoration-[var(--es-edge-strong)] decoration-1 underline-offset-4 hover:decoration-brand-main-300 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-brand-main-400"
                >
                    {label}
                </button>
            </PopoverTrigger>
            <PopoverContent side="bottom" align="start" sideOffset={8} className="w-[340px] max-w-[calc(100vw-32px)] gap-0 p-1.5">
                {hosts.length > 8 && (
                    <div data-search-field className="relative mb-1 rounded-md focus-within:shadow-[0_0_0_1px_var(--es-focus)]">
                        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-brand-main-450" />
                        <input
                            value={query}
                            onChange={(e) => setQuery(e.target.value)}
                            placeholder="Find a host"
                            aria-label="Find a host"
                            className="h-8 w-full rounded-md bg-transparent pl-8 pr-2 text-[13px] text-brand-main-50 placeholder:text-brand-main-450 focus:outline-none"
                        />
                    </div>
                )}
                <ul className="max-h-64 overflow-auto">
                    {shown.map((host) => (
                        <li key={host} className="flex h-8 items-center gap-2 rounded-md px-2.5 font-mono text-[12.5px] text-brand-main-100">
                            <span className="min-w-0 truncate">{host}</span>
                            {isWildcard(host) && (
                                <span className="ml-auto shrink-0 font-sans text-xs text-brand-main-450">any subdomain</span>
                            )}
                        </li>
                    ))}
                    {shown.length === 0 && (
                        <li className="px-2.5 py-2 text-[13px] text-brand-main-400">
                            <ListEmpty compact icon={SearchX} title="No matching hosts">
                            Try another hostname.
                        </ListEmpty>
                        </li>
                    )}
                </ul>
                <div className="mt-1 flex items-center justify-between border-t border-[var(--es-edge)] px-2.5 pt-2 pb-1 text-xs text-brand-main-450">
                    <span>
                        {label}
                        {wildCount > 0 && `, ${wildCount} by subdomain`}
                    </span>
                    {agentId && (
                        <Link
                            to="/deployments/agents/$agentId/settings"
                            params={{ agentId }}
                            className="text-brand-main-300 hover:text-brand-main-50"
                        >
                            Edit in agent settings
                        </Link>
                    )}
                </div>
            </PopoverContent>
        </Popover>
    )
}

// ─── Traffic ────────────────────────────────────────────────────────

const ROW = 'grid items-center gap-x-4 px-4 grid-cols-[minmax(0,1fr)_auto_auto] md:grid-cols-[150px_120px_minmax(0,1fr)_120px]'

interface TargetTotals {
    target: string
    count: number
    failed: number
    refused: number
    blocked: number
    firstSeen: string
    lastSeen: string
}

// One line per port (inbound) or host (outbound), newest activity first.
export function byTarget(rows: SandboxTrafficRow[] | undefined, direction: 'in' | 'out'): TargetTotals[] {
    const map = new Map<string, TargetTotals>()
    for (const r of rows ?? []) {
        if (r.direction !== direction) continue
        const t = map.get(r.target) ?? { target: r.target, count: 0, failed: 0, refused: 0, blocked: 0, firstSeen: r.firstSeen, lastSeen: r.lastSeen }
        t.count += r.count
        if (r.outcome === '5xx') t.failed += r.count
        if (r.outcome === '4xx') t.refused += r.count
        if (r.outcome === 'blocked') t.blocked += r.count
        if (Date.parse(r.firstSeen) < Date.parse(t.firstSeen)) t.firstSeen = r.firstSeen
        if (Date.parse(r.lastSeen) > Date.parse(t.lastSeen)) t.lastSeen = r.lastSeen
        map.set(r.target, t)
    }
    return [...map.values()].sort((a, b) => Date.parse(b.lastSeen) - Date.parse(a.lastSeen))
}

function TrafficSection({ title, targetLabel, rows, kind, children }: {
    title: string
    targetLabel: string
    rows: TargetTotals[]
    kind: 'in' | 'out'
    children: ReactNode
}) {
    return (
        <section aria-label={title} className="pt-3">
            <div className={`${ROW} h-8 text-xs text-brand-main-400`}>
                <h2 className="font-medium text-brand-main-200">{title}</h2>
                <span className="hidden md:block">{kind === 'in' ? 'Requests' : 'Lookups'}</span>
                <span className="hidden md:block">{kind === 'in' ? 'Problems' : 'Outcome'}</span>
                <span className="text-right">Last</span>
            </div>
            {rows.length === 0 ? children : (
                <ul className="border-t border-[var(--es-edge)]">
                    {rows.map((row) => <TrafficRow key={row.target} row={row} kind={kind} targetLabel={targetLabel} />)}
                </ul>
            )}
        </section>
    )
}

function TrafficRow({ row, kind, targetLabel }: { row: TargetTotals; kind: 'in' | 'out'; targetLabel: string }) {
    const labelId = useId()
    const problems = kind === 'in'
        ? [row.failed > 0 && `${row.failed} failed`, row.refused > 0 && `${row.refused} refused`].filter(Boolean).join(', ')
        : row.blocked > 0 ? (row.blocked === row.count ? 'blocked' : `${row.blocked} blocked`) : 'allowed'
    const bad = kind === 'in' ? row.failed + row.refused > 0 : row.blocked > 0
    return (
        <li className={`${ROW} min-h-10 border-b border-[var(--es-edge)] py-2`} aria-labelledby={labelId}>
            <span id={labelId} className="sr-only">{row.target === 'ssh' ? 'SSH' : `${targetLabel} ${row.target}`}</span>
            <span className="min-w-0 font-mono text-[13px] font-semibold text-brand-main-50 wrap-anywhere md:truncate">
                {targetName(row.target, kind)}
            </span>
            <span className="text-[13px] tabular-nums text-brand-main-100">
                {row.count.toLocaleString()} <span className="text-brand-main-400 md:hidden">{kind === 'out' ? 'lookups' : row.target === 'ssh' ? 'connections' : 'requests'}</span>
                {problems && <span className={`block md:hidden ${bad ? 'text-danger' : 'text-brand-main-400'}`}>{problems}</span>}
            </span>
            <span className={`hidden truncate text-[13px] md:block ${bad ? 'text-danger' : 'text-brand-main-400'}`}>
                {problems || 'none'}
            </span>
            <span className="text-right text-xs tabular-nums text-brand-main-400" title={`First seen ${new Date(row.firstSeen).toLocaleString()}`}>
                {relative(row.lastSeen)}
            </span>
        </li>
    )
}

function Note({ children, tone }: { children: ReactNode; tone?: 'bad' }) {
    return (
        <p className={`border-t border-[var(--es-edge)] px-4 py-4 text-[13px] ${tone === 'bad' ? 'text-danger' : 'text-brand-main-400'}`}>
            {children}
        </p>
    )
}

// ─── Helpers ────────────────────────────────────────────────────────

// Inbound rows are counted per port, plus one "ssh" row for SSH connections.
function targetName(target: string, kind: 'in' | 'out'): string {
    if (kind === 'out') return target
    return target === 'ssh' ? 'SSH' : `:${target}`
}

// The DNS proxy treats "*.example.com" as subdomains only, never the apex.
function isWildcard(host: string): boolean {
    return host.startsWith('*.')
}

function formatBytes(bytes: number): string {
    if (!bytes || bytes < 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
    return `${(bytes / Math.pow(k, i)).toFixed(i === 0 ? 0 : 1)} ${sizes[i]}`
}
