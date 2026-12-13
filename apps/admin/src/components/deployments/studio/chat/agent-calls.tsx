import { BookOpen, CornerDownRight, Pin, Repeat2, Wrench } from 'lucide-react'
import { useStudioStore } from '@/stores/studio-store'
import { useExecutionStore, type ExecutionEvent } from '@/stores/execution-store'
import { cn } from '@/lib/utils'
import { small } from '../config-panel/fields'
import { agentCalls } from '../testing/agent-trace'
import { parseObject } from '../testing/cases'
import { setPin } from '../testing/pins'

function pretty(s: string) {
    try { return JSON.stringify(JSON.parse(s), null, 2) } catch { return s }
}

export function AgentCalls({ events, nodeId, historical }: { events: ExecutionEvent[]; nodeId: string; historical: boolean }) {
    const nodes = useStudioStore((s) => s.nodes)
    const select = useStudioStore((s) => s.selectNode)
    const running = useExecutionStore((s) => s.isExecuting)
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const calls = agentCalls(events, nodeId)
    if (!calls.length) return null
    return <div className="ml-[21px] space-y-1 border-l border-[var(--es-edge-strong)] pl-2 pr-3">
        {calls.map((call, i) => {
            const node = !historical && nodes.find((n) => n.id === call.connectorId)
            const Icon = call.kind === 'fallback' ? Repeat2 : call.kind === 'skill' ? BookOpen : Wrench
            let output
            if (node && node.data.nodeType === 'agentTool' && call.status === 'succeeded' && call.output) {
                try { output = parseObject(call.output) } catch { /* Truncated tool previews cannot be pinned. */ }
            }
            return <details key={i} className="rounded-lg bg-brand-main-800/50 px-2 text-xs">
                <summary className="flex cursor-pointer list-none items-center gap-1.5 py-2 text-brand-main-200">
                    <Icon aria-hidden className="size-3.5 shrink-0" />
                    <span className="min-w-0 flex-1 truncate">{node ? node.data.label : call.name}</span>
                    {call.pinned && <Pin aria-label="Pinned result" className="size-3 text-info" />}
                    {!!call.duration && <span className="text-brand-main-400">{call.duration} ms</span>}
                    <span className={cn('capitalize', call.status === 'failed' ? 'text-danger' : call.status === 'succeeded' ? 'text-success' : 'text-info')}>{call.status}</span>
                </summary>
                <div className="space-y-2 pb-2">
                    <code className="break-all text-[11px] text-brand-main-300">{call.name}</code>
                    {([['Model input', call.input], ['Tool response', call.output]] as const).map(([label, value]) => value && <div key={label} className="space-y-1">
                        <span className="text-brand-main-400">{label}</span>
                        <pre className="max-h-48 overflow-auto whitespace-pre-wrap break-all rounded bg-brand-main-950 p-2 text-xs text-brand-main-100">{pretty(value)}</pre>
                    </div>)}
                    {node && <div className="flex flex-wrap gap-2">
                        <button type="button" className={small} onClick={() => select(node.id)}><CornerDownRight />Edit connection</button>
                        {output && <button type="button" className={small} disabled={running} onClick={() => setPin(node.id, pins[node.id] ? undefined : output)}>
                            <Pin />{pins[node.id] ? 'Unpin' : 'Pin tool result'}
                        </button>}
                    </div>}
                </div>
            </details>
        })}
    </div>
}
