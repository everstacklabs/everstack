import type { ReactNode } from 'react'
import { Icon } from '@iconify/react'
import { cn } from '@everstack/utils/functions/cn'

export type NoticeTone = 'danger' | 'warning' | 'info' | 'neutral'

const SURFACE: Record<NoticeTone, string> = {
    danger: 'bg-danger-surface',
    warning: 'bg-warning-surface',
    info: 'bg-info-surface',
    neutral: 'bg-[var(--es-control-bg)]',
}

const MARK: Record<NoticeTone, string> = {
    danger: 'border-danger-border text-danger',
    warning: 'border-warning-border text-warning',
    info: 'border-info-border text-info',
    neutral: 'border-[var(--es-edge-strong)] text-brand-main-300',
}

/**
 * Something about the license or plan a person should know or act on. Across
 * the top of the page it is a band; `card` draws it inside the content.
 */
export function NoticeBand({ tone, icon, title, action, card, children }: {
    tone: NoticeTone
    icon: string
    title: string
    action?: ReactNode
    /** Draw it as a card inside the page rather than a band across the top. */
    card?: boolean
    children?: ReactNode
}) {
    return (
        <div
            role={tone === 'danger' || tone === 'warning' ? 'alert' : 'status'}
            className={cn(
                'flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3',
                card ? 'rounded-[10px] border border-[var(--es-edge)]' : 'border-b border-[var(--es-edge)] md:px-6',
                SURFACE[tone],
            )}
        >
            <span className={cn('grid size-7 shrink-0 place-items-center rounded-md border', MARK[tone])}>
                <Icon icon={icon} aria-hidden="true" className="size-3.5" />
            </span>
            <div className="min-w-0 flex-1">
                <p className="text-[13px] font-medium text-brand-main-50">{title}</p>
                {children && <p className="text-[13px] text-brand-main-300">{children}</p>}
            </div>
            {action && <div className="flex shrink-0 items-center gap-2">{action}</div>}
        </div>
    )
}
