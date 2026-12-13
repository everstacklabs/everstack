import { ListEmpty } from '@/components/layout/shell/list-empty'
import { useMemo, useState } from 'react'
import { ArrowRight, Plus, MessagesSquare } from 'lucide-react'
import { useSessions } from '@/hooks/deployments/use-agents'
import { SessionStatus } from '@/server/agents'
import { Button } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'

const { Sheet, SheetContent, SheetHeader, SheetTitle, SheetBody } = ui

// Colour only where someone must act (waiting, approval, failed).
const STATUS_WORD: Record<number, { label: string; tone: 'ok' | 'warn' | 'bad' | 'idle'; busy?: boolean }> = {
    [SessionStatus.CREATED]: { label: 'Created', tone: 'idle' },
    [SessionStatus.RUNNING]: { label: 'Running', tone: 'idle', busy: true },
    [SessionStatus.WAITING_FOR_INPUT]: { label: 'Waiting', tone: 'warn' },
    [SessionStatus.WAITING_FOR_APPROVAL]: { label: 'Approval', tone: 'warn' },
    [SessionStatus.COMPLETED]: { label: 'Done', tone: 'idle' },
    [SessionStatus.FAILED]: { label: 'Failed', tone: 'bad' },
    [SessionStatus.CANCELLED]: { label: 'Cancelled', tone: 'idle' },
}

function formatRelativeTime(ts: { seconds?: bigint; nanos?: number } | string | undefined): string {
    if (!ts) return ''
    const now = Date.now()
    const then = typeof ts === 'string'
        ? new Date(ts).getTime()
        : Number(ts.seconds ?? 0n) * 1000 + Math.floor((ts.nanos ?? 0) / 1_000_000)
    const diffMs = now - then
    const mins = Math.floor(diffMs / 60_000)
    if (mins < 1) return 'just now'
    if (mins < 60) return `${mins}m ago`
    const hours = Math.floor(mins / 60)
    if (hours < 24) return `${hours}h ago`
    const days = Math.floor(hours / 24)
    return `${days}d ago`
}

interface ChatSessionSwitcherProps {
    agentId: string
    currentSessionId: string | null
    onSwitch: (sessionId: string) => void
    onNewSession: () => void
}

export function ChatSessionSwitcher({ agentId, currentSessionId, onSwitch, onNewSession }: ChatSessionSwitcherProps) {
    const [open, setOpen] = useState(false)
    const { data: sessions = [] } = useSessions({ agentId })
    const sortedSessions = useMemo(() => {
        return [...sessions].sort((a, b) => {
            const aTime = a.updatedAt?.seconds ? Number(a.updatedAt.seconds) : 0
            const bTime = b.updatedAt?.seconds ? Number(b.updatedAt.seconds) : 0
            return bTime - aTime
        })
    }, [sessions])

    return (
        <Sheet open={open} onOpenChange={setOpen}>
            <button type="button" className={QUIET_BUTTON} onClick={() => setOpen(true)}>
                Sessions
                <ArrowRight />
            </button>
            <SheetContent
                side="right"
                className="w-full sm:max-w-[420px] max-h-[100vh] overflow-hidden"
            >
                <SheetHeader>
                    <SheetTitle className="text-sm text-brand-main-50">Sessions</SheetTitle>
                </SheetHeader>
                <SheetBody className="py-4 flex h-full min-h-0 flex-col gap-3">
                    <div className="flex items-center justify-between gap-3 px-1">
                        <span className="text-xs tabular-nums text-brand-main-400">
                            {sortedSessions.length} session{sortedSessions.length === 1 ? '' : 's'}
                        </span>
                        <Button
                            type="button"
                            size="sm"
                            className="h-7"
                            onClick={() => { onNewSession(); setOpen(false) }}
                        >
                            <Plus />
                            New session
                        </Button>
                    </div>

                    <div className="min-h-0 flex-1 overflow-y-auto">
                        {sortedSessions.length === 0 && (
                            <ListEmpty compact icon={MessagesSquare} title="No sessions">
                                Start a conversation to see it here.
                            </ListEmpty>
                        )}
                        {sortedSessions.map((s) => {
                            const isCurrent = s.id === currentSessionId
                            const status = STATUS_WORD[s.status] ?? STATUS_WORD[SessionStatus.CREATED]
                            const label = s.summary || s.id.slice(0, 12)
                            return (
                                <button
                                    type="button"
                                    key={s.id}
                                    aria-current={isCurrent || undefined}
                                    onClick={() => { onSwitch(s.id); setOpen(false) }}
                                    className={cn(
                                        'flex w-full flex-col gap-1 border-t border-[var(--es-edge)] px-3 py-2.5 text-left outline-none transition-colors first:border-t-0 hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]',
                                        isCurrent && 'bg-[var(--es-press)]',
                                    )}
                                >
                                    <span
                                        className={cn('truncate text-[13px]', isCurrent ? 'font-medium text-brand-main-50' : 'text-brand-main-100')}
                                        {...replayMask}
                                    >
                                        {label}
                                    </span>
                                    <span className="flex items-center gap-3 text-xs text-brand-main-400">
                                        <StateWord tone={status.tone} busy={status.busy} className="text-xs">
                                            {status.label}
                                        </StateWord>
                                        {(s.turnCount ?? 0) > 0 && (
                                            <span className="tabular-nums">{s.turnCount} turn{s.turnCount === 1 ? '' : 's'}</span>
                                        )}
                                        {s.updatedAt && (
                                            <span className="tabular-nums">{formatRelativeTime(s.updatedAt)}</span>
                                        )}
                                    </span>
                                </button>
                            )
                        })}
                    </div>
                </SheetBody>
            </SheetContent>
        </Sheet>
    )
}
