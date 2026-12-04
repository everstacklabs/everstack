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
import { tabKeyTarget } from './model'

const { Tooltip } = ui

/** A quiet text link or text button: "Open trace", "Ask Assistant", "Unassign". */
export const QUIET_LINK =
  'inline-flex shrink-0 items-center gap-1 rounded-sm text-[12.5px] text-brand-main-200 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-[13px] [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/** A quiet action with a label: "Assign to me", "Ignore", and the diagnosis's second action. */
export const QUIET_ACTION =
  'inline-flex h-[30px] shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2.5 text-[13px] font-medium text-brand-main-300 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/** A text tab: see TextTabs. */
const TEXT_TAB =
  'inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2 text-[13px] text-brand-main-400 outline-none transition-colors hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] aria-selected:bg-[var(--es-hover)] aria-selected:text-brand-main-50'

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
 * status tabs, the Connect sheet's languages. One tab stop for the whole
 * list; the arrows, Home and End move the selection and the focus with it,
 * as a tab list is expected to.
 */
export function TextTabs<T extends string>({
  label,
  tabs,
  value,
  onChange,
  idPrefix,
  panelId,
  className,
  tabClassName,
}: {
  /** The tab list's name. */
  label: string
  tabs: readonly { key: T; label: ReactNode }[]
  value: T
  onChange: (value: T) => void
  /** With `panelId`, ties each tab to the panel it shows. */
  idPrefix?: string
  panelId?: string
  className?: string
  tabClassName?: string
}) {
  const buttons = useRef(new Map<T, HTMLButtonElement>())
  const selected = tabs.findIndex((t) => t.key === value)
  return (
    <div
      role="tablist"
      aria-label={label}
      className={cn('flex items-center gap-0.5', className)}
      onKeyDown={(e) => {
        if (e.metaKey || e.ctrlKey || e.altKey) return
        const next = tabKeyTarget(e.key, selected, tabs.length)
        const tab = next === null ? undefined : tabs[next]
        if (!tab) return
        e.preventDefault()
        buttons.current.get(tab.key)?.focus()
        if (tab.key !== value) onChange(tab.key)
      }}
    >
      {tabs.map((t, i) => {
        const on = i === selected
        return (
          <button
            key={t.key}
            ref={(el) => {
              if (el) buttons.current.set(t.key, el)
              else buttons.current.delete(t.key)
            }}
            type="button"
            role="tab"
            id={idPrefix ? `${idPrefix}-${t.key}` : undefined}
            aria-selected={on}
            aria-controls={panelId}
            // Roving focus: Tab reaches the open tab, the arrows reach the rest.
            tabIndex={on || (selected < 0 && i === 0) ? 0 : -1}
            onClick={() => onChange(t.key)}
            className={cn(TEXT_TAB, tabClassName)}
          >
            {t.label}
          </button>
        )
      })}
    </div>
  )
}
