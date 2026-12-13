/**
 * Small pieces the Memory pages share: the side sheet every flow opens in,
 * a failure said in place with its retry, and an agent's name as a chip.
 */
import { useEffect, useRef, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Bot, RefreshCw, TriangleAlert } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'

const { Button, Sheet, SheetBody, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } = ui

/** A group or panel heading: "Needs attention 2". */
export function GroupLabel({ children, count, className }: { children: ReactNode; count?: number; className?: string }) {
    return (
        <h2 className={cn('flex items-center gap-2 text-[13px] font-medium text-brand-main-50', className)}>
            {children}
            {count !== undefined && <span className="text-[13px] tabular-nums text-brand-main-400">{count}</span>}
        </h2>
    )
}

/** An agent's name, as the rows and panels draw it. */
export function AgentChip({ name, muted }: { name: string; muted?: boolean }) {
    return (
        <span
            className={cn(
                'inline-flex h-5 max-w-full items-center gap-1 rounded bg-[var(--es-hover)] px-1.5 text-[11px] text-brand-main-200 shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
                muted && 'text-brand-main-400',
            )}
            {...replayMask}
        >
            <Bot className="size-3 shrink-0 text-brand-main-400" aria-hidden />
            <span className="truncate">{name}</span>
        </span>
    )
}

/** A failed load or write, said where it happened, with its retry. */
export function ErrorBand({
    title,
    children,
    onRetry,
    retrying,
    action,
    className,
}: {
    title: string
    children?: ReactNode
    onRetry?: () => void
    retrying?: boolean
    /** A second way out, beside Try again. */
    action?: ReactNode
    className?: string
}) {
    return (
        <div
            role="alert"
            className={cn('flex flex-wrap items-start gap-3 rounded-lg border border-danger-border bg-danger-surface/60 px-3 py-2.5', className)}
        >
            <TriangleAlert className="mt-0.5 size-4 shrink-0 text-danger" aria-hidden />
            <div className="min-w-0 flex-1">
                <p className="text-[13px] font-medium text-brand-main-50">{title}</p>
                {children && <div className="mt-0.5 text-xs text-brand-main-200">{children}</div>}
                {(onRetry || action) && (
                    <div className="mt-2.5 flex flex-wrap items-center gap-2">
                        {onRetry && (
                            <Button variant="outline" size="xs" className="h-7 gap-1.5 px-2.5" onClick={onRetry} disabled={retrying}>
                                <RefreshCw className={cn('size-3.5', retrying && 'animate-spin')} aria-hidden />
                                Try again
                            </Button>
                        )}
                        {action}
                    </div>
                )}
            </div>
        </div>
    )
}

// A little longer than the sheet's 300ms close animation.
const CLOSE_MS = 400

/**
 * The side panel the Memory flows open in: a title that stays put, one
 * scrolling body, and a footer with a note on the left and the actions on
 * the right. While it slides shut it keeps showing what it showed open.
 */
export function MemorySheet({
    open,
    onOpenChange,
    title,
    description,
    note,
    actions,
    children,
}: {
    open: boolean
    onOpenChange: (open: boolean) => void
    title: ReactNode
    description?: ReactNode
    /** The footer's left side: what happens next. */
    note?: ReactNode
    actions: ReactNode
    children: ReactNode
}) {
    const view = { title, description, note, actions, children }
    const held = useRef(view)
    if (open) held.current = view
    const shown = open ? view : held.current
    useEffect(() => {
        if (open) return
        const timer = setTimeout(() => {
            held.current = { title: '', description: undefined, note: undefined, actions: null, children: null }
        }, CLOSE_MS)
        return () => clearTimeout(timer)
    }, [open])

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent className="flex w-full flex-col gap-0 border-l-brand-main-500 bg-brand-main-900 sm:max-w-lg">
                <SheetHeader className="min-w-0 py-3">
                    <div className="min-w-0">
                        <SheetTitle className="truncate text-sm font-medium text-brand-main-50">{shown.title}</SheetTitle>
                        {shown.description ? (
                            <SheetDescription className="mt-0.5 text-xs text-brand-main-400">{shown.description}</SheetDescription>
                        ) : (
                            <SheetDescription className="sr-only">Memory</SheetDescription>
                        )}
                    </div>
                </SheetHeader>
                <SheetBody className="scrollbar-macos min-w-0 overflow-x-hidden px-4 py-4">{shown.children}</SheetBody>
                <SheetFooter className="flex-row flex-wrap items-center gap-3 px-4 py-3 sm:justify-between">
                    {shown.note && <div className="min-w-0 flex-[1_1_9rem] text-xs text-brand-main-400">{shown.note}</div>}
                    <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2">{shown.actions}</div>
                </SheetFooter>
            </SheetContent>
        </Sheet>
    )
}

/** A form field's label and the hint under its control. */
export function Field({
    label,
    htmlFor,
    hint,
    children,
}: {
    label: ReactNode
    htmlFor?: string
    hint?: ReactNode
    children: ReactNode
}) {
    return (
        <div className="space-y-1.5">
            <label htmlFor={htmlFor} className="block text-xs text-brand-main-200">
                {label}
            </label>
            {children}
            {hint && <p className="text-xs text-brand-main-400">{hint}</p>}
        </div>
    )
}

/** "3 hours ago"; "never" when the server sent no time. */
export function writtenAgo(value: string, now = Date.now()): string {
    const t = Date.parse(value)
    if (!value || Number.isNaN(t)) return 'never'
    const s = Math.max(0, Math.round((now - t) / 1000))
    if (s < 45) return 'just now'
    const ago = (n: number, unit: string) => `${n} ${unit}${n === 1 ? '' : 's'} ago`
    const minutes = Math.max(1, Math.round(s / 60))
    if (minutes < 60) return ago(minutes, 'minute')
    const hours = Math.round(minutes / 60)
    if (hours < 24) return ago(hours, 'hour')
    const days = Math.round(hours / 24)
    if (days < 60) return ago(days, 'day')
    return ago(Math.round(days / 30), 'month')
}

export function formatDate(value: string): string {
    const t = Date.parse(value)
    if (!value || Number.isNaN(t)) return 'unknown'
    return new Date(t).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })
}
