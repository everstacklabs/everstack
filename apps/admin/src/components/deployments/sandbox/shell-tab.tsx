import { useState, lazy, Suspense } from 'react'
import { useSandboxInstances } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'

// Lazy-load xterm to save ~200KB from the main bundle
const XTerminal = lazy(() => import('./shell-terminal').then((mod) => ({ default: mod.ShellTerminal })))

interface ShellTabProps {
    sessionId?: string
}

export function ShellTab({ sessionId: initialSessionId }: ShellTabProps) {
    const [selectedSessionId, setSelectedSessionId] = useState(initialSessionId ?? '')
    const { data } = useSandboxInstances()
    const runningInstances = (data?.instances ?? []).filter((i) => i.status === 'running')

    // Only connect to sessions that are actually running — stale/stopped sessions
    // have no container and would fail the WebSocket upgrade immediately.
    const runningSessionIds = new Set(runningInstances.map((i) => i.sessionId))
    const validSelected = selectedSessionId && runningSessionIds.has(selectedSessionId) ? selectedSessionId : ''
    const sessionId = validSelected || runningInstances[0]?.sessionId

    return (
        <div className="flex flex-col h-full">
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
            </div>

            {/* Terminal */}
            <div className="flex-1 min-h-0 overflow-hidden">
                {sessionId ? (
                    <Suspense fallback={<div className="flex items-center justify-center h-full"><Loader loaderText="Loading terminal..." /></div>}>
                        <XTerminal sessionId={sessionId} />
                    </Suspense>
                ) : (
                    <div className="flex items-center justify-center h-full text-white/50">
                        Select a running sandbox session to open a shell
                    </div>
                )}
            </div>
        </div>
    )
}
