import { useState, useEffect } from 'react'
import { useSandboxStatsStream, useSandboxInstances, useSandboxExecutions } from '@/hooks/deployments/use-sandbox'

function formatBytes(bytes: number): string {
    if (bytes === 0) return '0 B'
    const k = 1024
    const sizes = ['B', 'KB', 'MB', 'GB']
    const i = Math.floor(Math.log(bytes) / Math.log(k))
    return `${(bytes / Math.pow(k, i)).toFixed(1)} ${sizes[i]}`
}

interface MetricsTabProps {
    sessionId?: string
}

export function MetricsTab({ sessionId: initialSessionId }: MetricsTabProps) {
    const [selectedSessionId, setSelectedSessionId] = useState(initialSessionId ?? '')
    const { data } = useSandboxInstances()
    const runningInstances = (data?.instances ?? []).filter((i) => i.status === 'running')

    // Only connect to sessions that are actually running
    const runningSessionIds = new Set(runningInstances.map((i) => i.sessionId))
    const validSelected = selectedSessionId && runningSessionIds.has(selectedSessionId) ? selectedSessionId : ''
    const sessionId = validSelected || runningInstances[0]?.sessionId
    const { stats, latestStats, isStreaming, start, stop } = useSandboxStatsStream(sessionId)

    // Auto-start streaming when sessionId changes
    useEffect(() => {
        if (sessionId && !isStreaming) {
            start()
        }
        return () => {
            stop()
        }
    }, [sessionId]) // eslint-disable-line react-hooks/exhaustive-deps

    // Find the sandbox ID for the selected session to load executions
    const selectedInstance = (data?.instances ?? []).find((i) => i.sessionId === sessionId)
    const { data: executionsData } = useSandboxExecutions(selectedInstance?.id ?? '', { limit: 50 })
    const executions = executionsData?.executions ?? []

    return (
        <div className="flex flex-col h-full overflow-y-auto">
            {/* Session selector */}
            <div className="flex items-center gap-3 px-4 py-2 border-b border-brand-main-600">
                <label className="text-xs text-white/50">Session:</label>
                <select
                    value={sessionId ?? ''}
                    onChange={(e) => setSelectedSessionId(e.target.value)}
                    className="bg-brand-main-800 border border-brand-main-600 text-white text-sm rounded px-2 py-1 min-w-[200px]"
                >
                    <option value="">Select a session...</option>
                    {runningInstances.map((inst) => (
                        <option key={inst.sessionId} value={inst.sessionId}>
                            {inst.sessionId} ({inst.image})
                        </option>
                    ))}
                </select>

                {isStreaming && (
                    <span className="flex items-center gap-1 text-xs text-green-400">
                        <span className="w-1.5 h-1.5 bg-green-500 rounded-full animate-pulse" />
                        Live
                    </span>
                )}
            </div>

            {!sessionId ? (
                <div className="flex-1 flex items-center justify-center text-white/50">
                    Select a running sandbox session to view metrics
                </div>
            ) : (
                <div className="p-4 space-y-6">
                    {/* Summary Cards */}
                    {latestStats && latestStats.cpuPercent != null && (
                        <div className="grid grid-cols-2 md:grid-cols-4 gap-4">
                            <StatCard
                                label="CPU Usage"
                                value={`${(latestStats.cpuPercent ?? 0).toFixed(1)}%`}
                                color={(latestStats.cpuPercent ?? 0) > 80 ? 'text-red-400' : 'text-green-400'}
                            />
                            <StatCard
                                label="Memory"
                                value={`${(latestStats.memoryPercent ?? 0).toFixed(1)}%`}
                                subtitle={`${formatBytes(latestStats.memoryUsage ?? 0)} / ${formatBytes(latestStats.memoryLimit ?? 0)}`}
                                color={(latestStats.memoryPercent ?? 0) > 80 ? 'text-red-400' : 'text-blue-400'}
                            />
                            <StatCard
                                label="PIDs"
                                value={String(latestStats.pids ?? 0)}
                                color="text-purple-400"
                            />
                            <StatCard
                                label="Network"
                                value={`${formatBytes(latestStats.networkRxBytes ?? 0)} / ${formatBytes(latestStats.networkTxBytes ?? 0)}`}
                                subtitle="RX / TX"
                                color="text-yellow-400"
                            />
                        </div>
                    )}

                    {/* CPU Usage Chart (text-based sparkline) */}
                    {stats.length > 0 && (
                        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4">
                            <h3 className="text-sm font-medium text-white/80 mb-3">CPU Usage Over Time</h3>
                            <div className="flex items-end gap-px h-20">
                                {stats.slice(-60).map((s, i) => (
                                    <div
                                        key={i}
                                        className="flex-1 bg-brand-secondary-500/70 rounded-t transition-all"
                                        style={{ height: `max(2px, ${Math.min(s.cpuPercent ?? 0, 100)}%)` }}
                                        title={`${(s.cpuPercent ?? 0).toFixed(1)}%`}
                                    />
                                ))}
                            </div>
                            <div className="flex justify-between text-xs text-white/30 mt-1">
                                <span>-{Math.min(stats.length, 60) * 2}s</span>
                                <span>now</span>
                            </div>
                        </div>
                    )}

                    {/* Memory Usage Chart */}
                    {stats.length > 0 && (
                        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4">
                            <h3 className="text-sm font-medium text-white/80 mb-3">Memory Usage Over Time</h3>
                            <div className="flex items-end gap-px h-20">
                                {stats.slice(-60).map((s, i) => (
                                    <div
                                        key={i}
                                        className="flex-1 bg-blue-500/70 rounded-t transition-all"
                                        style={{ height: `max(2px, ${Math.min(s.memoryPercent ?? 0, 100)}%)` }}
                                        title={`${formatBytes(s.memoryUsage ?? 0)} (${(s.memoryPercent ?? 0).toFixed(1)}%)`}
                                    />
                                ))}
                            </div>
                            <div className="flex justify-between text-xs text-white/30 mt-1">
                                <span>-{Math.min(stats.length, 60) * 2}s</span>
                                <span>now</span>
                            </div>
                        </div>
                    )}

                    {/* Execution History */}
                    {executions.length > 0 && (
                        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4">
                            <h3 className="text-sm font-medium text-white/80 mb-3">Execution History</h3>
                            <div className="space-y-2">
                                {executions.slice(0, 20).map((exec) => (
                                    <div
                                        key={exec.id}
                                        className="flex items-center gap-3 text-sm"
                                    >
                                        <span className={`w-2 h-2 rounded-full ${exec.exitCode === 0 ? 'bg-green-500' : 'bg-red-500'}`} />
                                        <span className="font-mono text-white/70 truncate flex-1" title={exec.command}>
                                            {exec.command.length > 80 ? exec.command.slice(0, 80) + '...' : exec.command}
                                        </span>
                                        <span className="text-white/40 text-xs">{exec.durationMs}ms</span>
                                        <span className={`text-xs ${exec.exitCode === 0 ? 'text-green-400' : 'text-red-400'}`}>
                                            exit {exec.exitCode}
                                        </span>
                                    </div>
                                ))}
                            </div>
                        </div>
                    )}
                </div>
            )}
        </div>
    )
}

function StatCard({
    label,
    value,
    subtitle,
    color,
}: {
    label: string
    value: string
    subtitle?: string
    color: string
}) {
    return (
        <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-3">
            <p className="text-xs text-white/50 uppercase">{label}</p>
            <p className={`text-xl font-bold ${color}`}>{value}</p>
            {subtitle && <p className="text-xs text-white/40">{subtitle}</p>}
        </div>
    )
}
