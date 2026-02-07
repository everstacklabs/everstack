import { useState, useRef, useEffect, useCallback } from 'react'
import { useSandboxLogs, useSandboxInstances } from '@/hooks/deployments/use-sandbox'
import { Iconify } from '@everstack/ui/icons'

interface LogsTabProps {
    sessionId?: string
}

export function LogsTab({ sessionId: initialSessionId }: LogsTabProps) {
    const [selectedSessionId, setSelectedSessionId] = useState(initialSessionId ?? '')
    const [filter, setFilter] = useState('')
    const [autoScroll, setAutoScroll] = useState(true)
    const logsEndRef = useRef<HTMLDivElement>(null)
    const containerRef = useRef<HTMLDivElement>(null)

    const { data } = useSandboxInstances()
    const runningInstances = (data?.instances ?? []).filter((i) => i.status === 'running')

    // Only connect to sessions that are actually running
    const runningSessionIds = new Set(runningInstances.map((i) => i.sessionId))
    const validSelected = selectedSessionId && runningSessionIds.has(selectedSessionId) ? selectedSessionId : ''
    const sessionId = validSelected || runningInstances[0]?.sessionId
    const { logs, isStreaming, startStreaming, stopStreaming, clearLogs } = useSandboxLogs(sessionId)

    const filteredLogs = filter
        ? logs.filter((line) => line.toLowerCase().includes(filter.toLowerCase()))
        : logs

    // Auto-scroll to bottom
    useEffect(() => {
        if (autoScroll && logsEndRef.current) {
            logsEndRef.current.scrollIntoView({ behavior: 'smooth' })
        }
    }, [filteredLogs.length, autoScroll])

    // Detect manual scroll up to disable auto-scroll
    const handleScroll = useCallback(() => {
        if (!containerRef.current) return
        const { scrollTop, scrollHeight, clientHeight } = containerRef.current
        const isAtBottom = scrollHeight - scrollTop - clientHeight < 50
        setAutoScroll(isAtBottom)
    }, [])

    return (
        <div className="flex flex-col h-full">
            {/* Controls */}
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

                <input
                    type="text"
                    placeholder="Filter logs..."
                    value={filter}
                    onChange={(e) => setFilter(e.target.value)}
                    className="bg-brand-main-800 border border-brand-main-600 text-white text-sm rounded px-2 py-1 ml-2 w-48"
                />

                <div className="flex-1" />

                {isStreaming ? (
                    <button
                        onClick={stopStreaming}
                        className="flex items-center gap-1 text-xs bg-red-500/20 text-red-400 border border-red-500/30 rounded px-2 py-1 hover:bg-red-500/30"
                    >
                        <Iconify.Icon icon="heroicons:stop-solid" className="size-3" />
                        Stop
                    </button>
                ) : (
                    <button
                        onClick={startStreaming}
                        disabled={!sessionId}
                        className="flex items-center gap-1 text-xs bg-green-500/20 text-green-400 border border-green-500/30 rounded px-2 py-1 hover:bg-green-500/30 disabled:opacity-50"
                    >
                        <Iconify.Icon icon="heroicons:play-solid" className="size-3" />
                        Stream
                    </button>
                )}

                <button
                    onClick={clearLogs}
                    className="text-xs text-white/50 hover:text-white/70"
                >
                    Clear
                </button>
            </div>

            {/* Log lines */}
            <div
                ref={containerRef}
                onScroll={handleScroll}
                className="flex-1 overflow-y-auto bg-brand-main-900 p-2 font-mono text-xs"
            >
                {filteredLogs.length === 0 ? (
                    <div className="flex items-center justify-center h-full text-white/30">
                        {sessionId ? 'No logs yet. Click Stream to start.' : 'Select a session to view logs.'}
                    </div>
                ) : (
                    filteredLogs.map((line, i) => (
                        <div key={i} className="text-white/80 py-0.5 hover:bg-white/5 px-1 whitespace-pre-wrap break-all">
                            {line}
                        </div>
                    ))
                )}
                <div ref={logsEndRef} />
            </div>

            {/* Jump to bottom */}
            {!autoScroll && filteredLogs.length > 0 && (
                <button
                    onClick={() => {
                        setAutoScroll(true)
                        logsEndRef.current?.scrollIntoView({ behavior: 'smooth' })
                    }}
                    className="absolute bottom-4 right-4 bg-brand-secondary-600 text-white text-xs rounded-full px-3 py-1 shadow-lg"
                >
                    Jump to latest
                </button>
            )}
        </div>
    )
}
