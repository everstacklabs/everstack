import { cn } from '@/lib/utils'
import { Iconify } from '@everstacklabs/ui/icons'
import { PlatformSourceBadge } from '@/components/deployments/channels/channel-status-badge'

type SessionTileProps = {
    session: {
        id: string
        agentId: string
        agentName?: string
        status: string
        source?: string
        platformUserName?: string
        lastMessage?: string
        turnCount: number
        totalTokens: number
        updatedAt: string
    }
    onClick?: () => void
    isSelected?: boolean
}

const STATUS_COLORS: Record<string, string> = {
    running: 'border-blue-400 bg-blue-50/50',
    created: 'border-neutral-300 bg-neutral-50/50',
    completed: 'border-emerald-300 bg-emerald-50/50',
    failed: 'border-red-300 bg-red-50/50',
    waiting_for_input: 'border-amber-300 bg-amber-50/50',
}

const STATUS_DOT: Record<string, string> = {
    running: 'bg-blue-500 animate-pulse',
    created: 'bg-neutral-400',
    completed: 'bg-emerald-500',
    failed: 'bg-red-500',
    waiting_for_input: 'bg-amber-500 animate-pulse',
}

export function SessionTile({ session, onClick, isSelected }: SessionTileProps) {
    const statusColor = STATUS_COLORS[session.status] ?? STATUS_COLORS.created
    const dotColor = STATUS_DOT[session.status] ?? STATUS_DOT.created

    const timeAgo = formatTimeAgo(session.updatedAt)

    return (
        <button
            onClick={onClick}
            className={cn(
                'w-full rounded-lg border p-3 text-left transition-all hover:shadow-sm',
                statusColor,
                isSelected && 'ring-2 ring-blue-500',
            )}
        >
            <div className="flex items-start justify-between gap-2">
                <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-2">
                        <span className={cn('h-2 w-2 shrink-0 rounded-full', dotColor)} />
                        <span className="truncate text-sm font-medium">
                            {session.agentName ?? 'Agent'}
                        </span>
                    </div>

                    {session.platformUserName && (
                        <div className="mt-1 flex items-center gap-1.5 text-xs text-muted-foreground">
                            <Iconify.Icon icon="lucide:user" className="h-3 w-3" />
                            {session.platformUserName}
                        </div>
                    )}

                    {session.lastMessage && (
                        <p className="mt-1.5 line-clamp-2 text-xs text-muted-foreground">
                            {session.lastMessage}
                        </p>
                    )}
                </div>

                {session.source && session.source !== 'admin_ui' && (
                    <PlatformSourceBadge source={session.source} />
                )}
            </div>

            <div className="mt-2 flex items-center justify-between text-xs text-muted-foreground">
                <span>{session.turnCount} turns</span>
                <span>{timeAgo}</span>
            </div>
        </button>
    )
}

function formatTimeAgo(dateStr: string): string {
    const date = new Date(dateStr)
    const now = new Date()
    const diffMs = now.getTime() - date.getTime()
    const diffMin = Math.floor(diffMs / 60000)

    if (diffMin < 1) return 'just now'
    if (diffMin < 60) return `${diffMin}m ago`
    const diffHr = Math.floor(diffMin / 60)
    if (diffHr < 24) return `${diffHr}h ago`
    const diffDay = Math.floor(diffHr / 24)
    return `${diffDay}d ago`
}
