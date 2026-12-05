/**
 * Small building blocks for the trace detail overlay, in the look of the
 * request log sheet (`logs/log-detail-sheet.tsx`): a copy button, a status
 * chip, the meta-line dot, a segmented switch, underline tabs, and the
 * message card with a Rendered/Raw toggle that long content folds inside.
 *
 * Labels on these are string literals on purpose: session replay records
 * attributes, so no title or aria-label may carry span names, models or ids.
 */
import { SlidingMark } from '@/components/layout/shell/sliding-tabs'
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import Markdown from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { Check, CircleCheck, CircleX, Copy } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { SLIDING_MARK, useSlidingEdges } from '@everstack/ui/hooks'
import { MARKDOWN_COMPONENTS } from './markdown-code'
import { QUIET_ICON_BUTTON } from './saved-views'

const REMARK_PLUGINS = [remarkGfm]

export function CopyButton({ text, className }: { text: string; className?: string }) {
    const [done, setDone] = useState(false)
    return (
        <button
            type='button'
            aria-label='Copy'
            onClick={async (e) => {
                e.stopPropagation()
                try {
                    await navigator.clipboard.writeText(text)
                    setDone(true)
                    setTimeout(() => setDone(false), 1500)
                } catch {
                    // clipboard unavailable outside secure contexts
                }
            }}
            className={cn(QUIET_ICON_BUTTON, 'size-6', className)}
        >
            {done ? <Check className='size-3.5 text-success' /> : <Copy className='size-3.5' />}
        </button>
    )
}

/** OK in green, Failed in red. `size` follows the text it sits beside. */
export function StatusChip({ failed, label }: { failed: boolean; label?: string }) {
    const Icon = failed ? CircleX : CircleCheck
    return (
        <span
            className={cn(
                'inline-flex h-[22px] shrink-0 items-center gap-1.5 self-center rounded-md pr-2 pl-1.5 text-xs font-medium',
                failed ? 'bg-danger-surface text-danger' : 'bg-success-surface text-success',
            )}
        >
            <Icon className='size-3.5' aria-hidden />
            {label ?? (failed ? 'Failed' : 'OK')}
        </span>
    )
}

/** The separator between items on a meta line; centred, not on the baseline. */
export function MetaDot() {
    return <span aria-hidden className='size-[3px] shrink-0 self-center rounded-full bg-brand-main-450' />
}

export function Kbd({ children }: { children: ReactNode }) {
    return (
        <kbd className='grid h-[17px] min-w-[17px] place-items-center rounded px-1 font-mono text-[10.5px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
            {children}
        </kbd>
    )
}

export function Segmented<T extends string>({
    value,
    options,
    onChange,
}: {
    value: T
    options: readonly { value: T; label: string }[]
    onChange: (value: T) => void
}) {
    return (
        <span ref={ref} role='radiogroup' aria-label='View' className='relative inline-flex shrink-0 rounded-[7px] bg-[var(--es-control-bg)] p-0.5 text-xs'>
            <SlidingMark rowRef={ref} watch={value} variant='pill' className='rounded-[5px] bg-[var(--es-press)] shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]' />
            {options.map((o) => {
                const on = o.value === value
                return (
                    <button
                        key={o.value}
                        type='button'
                        role='radio'
                        aria-checked={on}
                        data-tab-on={on || undefined}
                        onClick={() => onChange(o.value)}
                        className={cn(
                            'relative h-6 rounded-[5px] px-2.5 outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                            on ? 'text-brand-main-50' : 'text-brand-main-400 hover:text-brand-main-50',
                        )}
                    >
                        {o.label}
                    </button>
                )
            })}
        </span>
    )
}

/** Tab strip with an underline on the active tab; counts sit after the label.
 * The underline slides between tabs with the console's direction-aware motion. */
export function UnderlineTabs<T extends string>({
    value,
    tabs,
    onChange,
    gutter,
    aside,
}: {
    value: T
    tabs: readonly { value: T; label: string; count?: number }[]
    onChange: (value: T) => void
    gutter: number
    aside?: ReactNode
}) {
    const ref = useRef<HTMLDivElement>(null)
    const mark = useSlidingEdges(ref, '[data-tab-on]', value)
    return (
        <div
            className='flex shrink-0 flex-wrap items-end justify-between gap-x-4 gap-y-1 border-b border-[var(--es-edge)] text-[13px]'
            style={{ paddingLeft: gutter, paddingRight: gutter }}
        >
            <div ref={ref} role='tablist' className='relative flex max-w-full items-end gap-4 overflow-x-auto scrollbar-hide'>
                {tabs.map((t) => {
                    const on = t.value === value
                    return (
                        <button
                            key={t.value}
                            type='button'
                            role='tab'
                            aria-selected={on}
                            data-tab-on={on || undefined}
                            onClick={() => onChange(t.value)}
                            className={cn(
                                'relative flex items-baseline gap-1 pt-2 pb-2.5 outline-none transition-colors focus-visible:text-brand-main-50',
                                on ? 'text-brand-main-50' : 'text-brand-main-400 hover:text-brand-main-100',
                            )}
                        >
                            {t.label}
                            {t.count !== undefined && t.count > 0 && (
                                <span className='text-[12px] text-brand-main-450 tabular-nums'>{t.count}</span>
                            )}
                        </button>
                    )
                })}
                {mark && <span aria-hidden className={cn(SLIDING_MARK, 'bottom-0 h-[1.5px] rounded-full bg-brand-main-50')} style={mark} />}
            </div>
            {aside && <span className='ml-auto flex items-center gap-1 self-center py-1'>{aside}</span>}
        </div>
    )
}

export const CARD = 'overflow-hidden rounded-[9px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'

/** Long content folds to `max` px with a fade and a "show all" link. */
export function Fold({ children, max, more = 'Show full text' }: { children: ReactNode; max: number; more?: string }) {
    const ref = useRef<HTMLDivElement>(null)
    const [tall, setTall] = useState(false)
    const [open, setOpen] = useState(false)
    useLayoutEffect(() => {
        const el = ref.current
        if (el) setTall(el.scrollHeight > max + 24)
    }, [children, max])
    const folded = tall && !open
    return (
        <>
            <div ref={ref} className={cn('relative', folded && 'overflow-hidden')} style={folded ? { maxHeight: max } : undefined}>
                {children}
                {folded && (
                    <div
                        aria-hidden
                        className='pointer-events-none absolute inset-x-0 bottom-0 h-10 bg-gradient-to-b from-transparent to-[var(--es-sheet-bg)]'
                    />
                )}
            </div>
            {tall && (
                <button
                    type='button'
                    onClick={() => setOpen(!open)}
                    className='px-3 pb-2.5 text-xs text-brand-secondary-300 hover:text-brand-secondary-200'
                >
                    {open ? 'Show less' : more}
                </button>
            )}
        </>
    )
}

export const PROSE =
    'prose prose-sm prose-invert max-w-none text-[13px] leading-[1.55] break-words text-brand-main-200 light:prose-neutral prose-p:my-1.5 prose-headings:text-brand-main-50 prose-strong:text-brand-main-50 prose-code:before:content-none prose-code:after:content-none prose-code:rounded prose-code:bg-[var(--es-control-bg)] prose-code:px-1 prose-code:py-px prose-code:text-[12px] prose-code:font-normal prose-code:text-brand-main-200 prose-pre:my-2 prose-pre:rounded-lg [&_pre_code]:bg-transparent [&_pre_code]:p-0 [&_pre_code]:text-[12px] prose-thead:border-[var(--es-edge-strong)] prose-tr:border-[var(--es-edge)] prose-table:my-2 prose-table:text-[12.5px] prose-th:font-medium prose-th:text-brand-main-400 prose-td:py-1.5'

export function MarkdownText({ text }: { text: string }) {
    return (
        <div className={PROSE}>
            <Markdown remarkPlugins={REMARK_PLUGINS} components={MARKDOWN_COMPONENTS}>
                {text}
            </Markdown>
        </div>
    )
}

/**
 * One message: a quiet header (role, meta, Rendered/Raw when the text is
 * markdown, copy) over the body. `children` replaces the text body for
 * non-text content (tool calls, images, JSON).
 */
export function MessageCard({
    role,
    meta,
    text,
    markdown = false,
    trailing,
    children,
}: {
    role: string
    meta?: string
    text?: string
    markdown?: boolean
    trailing?: ReactNode
    children?: ReactNode
}) {
    const [raw, setRaw] = useState(false)
    const formatRef = useRef<HTMLSpanElement>(null)
    const rendered = markdown && !raw
    return (
        <div className={CARD}>
            <div className='flex h-7 items-center gap-2 border-b border-[var(--es-edge)] bg-white/[0.02] pr-1 pl-3 text-[11.5px] text-brand-main-400 light:bg-black/[0.02]'>
                <span className='truncate'>
                    {role}
                    {meta && <span className='text-brand-main-450'> · {meta}</span>}
                </span>
                <span className='ml-auto flex shrink-0 items-center gap-1'>
                    {trailing}
                    {markdown && (
                        <span ref={formatRef} role='group' aria-label='Format' className='relative inline-flex rounded-md p-0.5 text-[11.5px]'>
                            <SlidingMark rowRef={formatRef} watch={raw} variant='pill' className='rounded bg-[var(--es-press)]' />
                            {(['Rendered', 'Raw'] as const).map((m) => {
                                const on = (m === 'Raw') === raw
                                return (
                                    <button
                                        key={m}
                                        type='button'
                                        aria-pressed={on}
                                        data-tab-on={on || undefined}
                                        onClick={() => setRaw(m === 'Raw')}
                                        className={cn(
                                            'relative rounded px-1.5 py-px transition-colors',
                                            on ? 'text-brand-main-50' : 'text-brand-main-450 hover:text-brand-main-50',
                                        )}
                                    >
                                        {m}
                                    </button>
                                )
                            })}
                        </span>
                    )}
                    {text && <CopyButton text={text} />}
                </span>
            </div>
            <Fold max={rendered ? 320 : 240}>
                {children ??
                    (rendered ? (
                        <div className='px-3 pt-2 pb-2.5'>
                            <MarkdownText text={text ?? ''} />
                        </div>
                    ) : (
                        <div className='px-3 pt-2 pb-2.5 text-[13px] leading-[1.55] break-words whitespace-pre-wrap text-brand-main-200'>
                            {text}
                        </div>
                    ))}
            </Fold>
        </div>
    )
}
