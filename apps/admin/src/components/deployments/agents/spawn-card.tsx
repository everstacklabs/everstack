import { useState } from 'react'
import { ChevronDown, GitBranch } from 'lucide-react'
import { ui } from '@everstack/ui'
import type { AgentStreamEvent } from '@/hooks/deployments/use-agents'
import { cn } from '@/lib/utils'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { ToolCallCard, ToolStateMark } from './tool-call-card'

const { Collapsible, CollapsibleContent, CollapsibleTrigger } = ui

interface SpawnCardProps {
    task: string
    agentId?: string
    events: AgentStreamEvent[]
    status: 'running' | 'done' | 'failed'
    tokensUsed?: number
    durationMs?: number
}

export function SpawnCard({
    task,
    agentId,
    events,
    status,
    tokensUsed,
    durationMs,
}: SpawnCardProps) {
    const [open, setOpen] = useState(status === 'running')

    // Collect child text chunks
    const childText = events
        .filter((e) => e.type === 'llm.chunk')
        .map((e) => e.textDelta)
        .join('')

    // Collect child tool calls
    const childToolStarts = events.filter((e) => e.type === 'tool_call.start')
    const childToolEnds = events.filter((e) => e.type === 'tool_call.end')

    return (
        <Collapsible open={open} onOpenChange={setOpen}>
            <CollapsibleTrigger asChild>
                <button
                    type="button"
                    aria-expanded={open}
                    className="es-raised flex w-full items-center gap-2 rounded-md px-3 py-1.5 text-left transition-colors hover:bg-[var(--es-hover)]"
                >
                    <ToolStateMark status={status} />
                    <GitBranch className="size-3 shrink-0 text-brand-main-400" />
                    <span className="font-mono text-xs text-brand-main-200">spawn</span>
                    {agentId && (
                        <span className="font-mono text-[11px] text-brand-main-450">{agentId.slice(0, 8)}</span>
                    )}
                    <span className="min-w-0 max-w-[200px] truncate text-[11px] text-brand-main-300">{task}</span>
                    <span className="ml-auto flex shrink-0 items-center gap-2 text-[11px] tabular-nums text-brand-main-400">
                        {tokensUsed != null && tokensUsed > 0 && (
                            <span>{tokensUsed} tok</span>
                        )}
                        {durationMs != null && durationMs > 0 && (
                            <span>{durationMs}ms</span>
                        )}
                        <ChevronDown
                            className={cn(
                                'size-3 text-brand-main-400 transition-transform',
                                open && 'rotate-180',
                            )}
                        />
                    </span>
                </button>
            </CollapsibleTrigger>
            <CollapsibleContent>
                <div className="ml-4 mt-1 space-y-1.5 border-l border-[var(--es-edge)] pl-3">
                    {/* Child tool calls */}
                    {childToolStarts.map((tc, i) => {
                        const ended = childToolEnds.find((e) => e.toolCallId === tc.toolCallId)
                        return (
                            <ToolCallCard
                                key={`${tc.toolCallId}-${i}`}
                                toolCallId={tc.toolCallId}
                                toolName={tc.toolName}
                                toolArgs={tc.toolArgs}
                                toolResult={ended?.toolResult}
                                toolSuccess={ended?.toolSuccess}
                                toolDurationMs={ended?.toolDurationMs}
                                status={ended ? (ended.toolSuccess ? 'done' : 'failed') : 'running'}
                            />
                        )
                    })}

                    {/* Child text output */}
                    {childText && (
                        <div className="es-raised whitespace-pre-wrap rounded-md p-2 text-xs text-brand-main-300">
                            {childText}
                        </div>
                    )}

                    {events.length === 0 && status === 'running' && (
                        <div className="py-1 text-[11px]">
                            <StateWord tone="idle" busy className="font-normal">
                                Starting...
                            </StateWord>
                        </div>
                    )}
                </div>
            </CollapsibleContent>
        </Collapsible>
    )
}
