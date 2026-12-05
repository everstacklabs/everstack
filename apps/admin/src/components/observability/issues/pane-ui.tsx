/**
 * Small pieces the issue pane and the issue list share: the quiet text
 * styles, diagnosis text with inline code, a copy button and the section
 * header. Sections are set apart by space and type, never by a box.
 */
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Check, Copy } from 'lucide-react'
import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { inlineCodeSegments } from './diagnosis'

const { Tooltip } = ui

/** A quiet text link or text button: "Open trace", "Ask Assistant", "Unassign". */
export const QUIET_LINK =
  'inline-flex shrink-0 items-center gap-1 rounded-sm text-[12.5px] text-brand-main-200 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-[13px] [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/** A quiet action with a label: "Assign to me", "Ignore", and the diagnosis's second action. */
export const QUIET_ACTION =
  'inline-flex h-[30px] shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[13px] font-medium text-brand-main-300 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/**
 * Diagnosis text: plain text in which paired backticks mark inline code.
 * Rendered as text nodes, so nothing in it is ever read as markup.
 */
export function DiagnosisText({ text, codeClassName }: { text: string; codeClassName?: string }) {
  return (
    <>
      {inlineCodeSegments(text).map((s, i) =>
        s.code ? (
          <code key={i} className={cn('font-mono text-[0.9em] text-brand-main-50 [overflow-wrap:anywhere]', codeClassName)}>
            {s.text}
          </code>
        ) : (
          <span key={i}>{s.text}</span>
        ),
      )}
    </>
  )
}

/**
 * Copies a value and shows a check for a moment. The label is fixed product
 * text; the copied value never reaches an attribute.
 */
export function CopyButton({ value, label, className }: { value: string; label: string; className?: string }) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  const copy = async () => {
    try {
      await copyToClipboard(value)
      setCopied(true)
      window.clearTimeout(timer.current)
      timer.current = window.setTimeout(() => setCopied(false), 1500)
    } catch {
      setCopied(false)
    }
  }
  return (
    <Tooltip content={copied ? 'Copied' : label}>
      <button
        type="button"
        onClick={() => void copy()}
        className={cn(
          'inline-grid size-6 shrink-0 place-items-center rounded-md text-brand-main-450 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
          className,
        )}
      >
        {copied ? <Check className="size-[13px] text-success" aria-hidden /> : <Copy className="size-[13px]" aria-hidden />}
        <span className="sr-only">{label}</span>
      </button>
    </Tooltip>
  )
}

/** A section's title with its quiet aside on the right. */
export function SectionHead({ title, aside }: { title: string; aside?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <h3 className="text-[13px] font-medium text-brand-main-100">{title}</h3>
      {aside && <div className="flex min-w-0 items-center gap-3 text-xs text-brand-main-450">{aside}</div>}
    </div>
  )
}

/** A label and value row of the Details and Attributes lists. */
export function PropRow({
  label,
  mono,
  top,
  children,
}: {
  label: ReactNode
  /** The label is a key (an attribute name), set in mono. */
  mono?: boolean
  /** The value runs over several lines: keep the label on the first. */
  top?: boolean
  children: ReactNode
}) {
  return (
    <>
      <dt
        className={cn(
          'min-w-0 text-brand-main-450 [overflow-wrap:anywhere]',
          mono ? 'font-mono text-xs leading-[29px]' : 'text-[13px] leading-[29px]',
          top ? 'self-start' : 'self-center',
        )}
      >
        {label}
      </dt>
      <dd className="flex min-h-[29px] min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-[13px] text-brand-main-100">{children}</dd>
    </>
  )
}

/** The two-column list PropRow sits in. */
export function PropList({ children, className }: { children: ReactNode; className?: string }) {
  return <dl className={cn('grid grid-cols-[124px_minmax(0,1fr)] gap-x-3 gap-y-0.5', className)}>{children}</dl>
}

/**
 * Quiet text tabs: the pane's Details / Occurrences switch, the list's
 * status tabs, the Connect sheet's languages. The shell's page views.
 */
export { PageViews as TextTabs } from '@/components/layout/shell/page-views'
