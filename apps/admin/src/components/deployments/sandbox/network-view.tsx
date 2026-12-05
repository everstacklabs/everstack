import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Search, ShieldCheck, ShieldOff, Globe } from 'lucide-react'
import { useEgressPolicy, useSandboxStatsStream } from '@/hooks/deployments/use-sandbox'
import { useAgent } from '@/hooks/deployments/use-agents'
import type { EgressPolicy } from '@/server/sandbox'
import { useSandboxContext } from './sandbox-context'
import { isSandboxRunning } from './lifecycle'

const { Popover, PopoverContent, PopoverTrigger } = ui

// Network for one sandbox: the rule it runs under and the traffic it has
// moved. Per-host lookups are not recorded yet (the DNS proxy has no audit
// sink wired), so this page says so instead of showing an empty table.

export function NetworkView() {
    const { activeSandboxId, activeSessionId, instances } = useSandboxContext()
    const instance = instances.find((item) => item.id === activeSandboxId)
    const policy = useEgressPolicy(activeSandboxId)
    // A stopped sandbox keeps its session id; only stream while it runs.
    const running = !!instance && isSandboxRunning(instance)
    const statsSession = running ? activeSessionId : undefined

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
            <div className="flex min-h-0 flex-1 items-center justify-center px-6 py-16">
                <EmptyLookups mode={policy.data?.mode} name={instance?.name} />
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
                    <span>{statsSession ? 'Waiting for the first reading…' : 'Shown while the sandbox runs'}</span>
                )}
            </div>
        </div>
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
                    <div className="relative mb-1">
                        <Search className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-brand-main-450" />
                        <input
                            value={query}
                            onChange={(e) => setQuery(e.target.value)}
                            placeholder="Find a host"
                            aria-label="Find a host"
                            className="h-8 w-full rounded-md bg-[var(--es-control-bg)] pl-8 pr-2 text-[13px] text-brand-main-50 placeholder:text-brand-main-450 focus:outline-none"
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
                        <li className="px-2.5 py-2 text-[13px] text-brand-main-400">No host matches “{query.trim()}”.</li>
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

// ─── Empty state ────────────────────────────────────────────────────

function EmptyLookups({ mode, name }: { mode: EgressPolicy['mode'] | undefined; name: string | undefined }) {
    const who = name || 'this sandbox'
    const body = mode === 'deny'
        ? `${capitalize(who)} can't reach the network, so there is nothing to look up.`
        : `The rule above is what applies. A list of each host ${who} looks up, and whether it got through, isn't recorded yet.`
    return (
        <div className="max-w-sm text-center">
            <h3 className="text-sm font-medium text-brand-main-100">
                {mode === 'deny' ? 'No outbound traffic' : 'Lookups aren’t recorded yet'}
            </h3>
            <p className="mt-1.5 text-[13px] leading-relaxed text-brand-main-400">{body}</p>
        </div>
    )
}

// ─── Helpers ────────────────────────────────────────────────────────

// The DNS proxy treats "*.example.com" as subdomains only, never the apex.
function isWildcard(host: string): boolean {
    return host.startsWith('*.')
}

function capitalize(s: string): string {
    return s.charAt(0).toUpperCase() + s.slice(1)
}

function formatBytes(bytes: number): string {
    if (!bytes || bytes < 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB', 'TB']
    const i = Math.min(sizes.length - 1, Math.floor(Math.log(bytes) / Math.log(k)))
    return `${(bytes / Math.pow(k, i)).toFixed(i === 0 ? 0 : 1)} ${sizes[i]}`
}
