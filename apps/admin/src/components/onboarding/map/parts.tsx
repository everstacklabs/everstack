// Small pieces the rail and the kit share: a copy button, a code block, a
// labelled value, the "waiting" row, a segmented control and a numbered
// list of things to do.
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { Check, Copy } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import {
  SEGMENTED_LIST_CLASS,
  SEGMENTED_TRIGGER_CLASS,
  SlidingTabsList,
} from '@/components/layout/shell/sliding-tabs'
import { replayMask } from '@/lib/replay-privacy'

const { Tabs, TabsTrigger } = ui

export function CopyButton({
  value,
  label = 'Copy',
  onCopied,
  className,
}: {
  value: string
  label?: string
  // Copying is the user acting on a step: callers start listening here.
  onCopied?: () => void
  className?: string
}) {
  const [copied, setCopied] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)
  useEffect(() => () => {
    if (timer.current) clearTimeout(timer.current)
  }, [])
  const copy = async () => {
    try {
      await navigator.clipboard?.writeText(value)
    } catch {
      // Clipboard can be blocked; the text is on screen to select by hand.
    }
    onCopied?.()
    setCopied(true)
    if (timer.current) clearTimeout(timer.current)
    timer.current = setTimeout(() => setCopied(false), 1200)
  }
  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      onClick={() => void copy()}
      className={cn('gap-1.5 px-2', className)}
    >
      {copied ? <Check className="size-3" /> : <Copy className="size-3" />}
      {copied ? 'Copied' : label}
    </Button>
  )
}

// Monospace text on the subtle fill, with its copy button underneath.
// `shown` is what is drawn (a masked key, say); `copy` is what is copied.
export function Code({
  shown,
  copy,
  copyLabel,
  secret = false,
  onCopied,
  prose = false,
}: {
  shown: ReactNode
  copy?: string
  copyLabel?: string
  // Holds a secret: hidden from session replay.
  secret?: boolean
  onCopied?: () => void
  // Sentences rather than code (the setup prompt).
  prose?: boolean
}) {
  return (
    <div className="grid gap-1.5">
      <pre
        {...(secret ? replayMask : {})}
        className={cn(
          'm-0 whitespace-pre-wrap rounded-lg bg-brand-main-800 px-3 py-2.5 text-brand-main-100 [overflow-wrap:anywhere]',
          prose ? 'max-h-64 overflow-y-auto font-sans text-xs leading-relaxed' : 'font-mono text-xs leading-relaxed',
        )}
      >
        {shown}
      </pre>
      {copy !== undefined && (
        <div className="justify-self-end">
          <CopyButton value={copy} label={copyLabel} onCopied={onCopied} />
        </div>
      )}
    </div>
  )
}

export function KeyValue({
  label,
  shown,
  copy,
  secret = false,
  onCopied,
}: {
  label: string
  shown: string
  copy: string
  secret?: boolean
  onCopied?: () => void
}) {
  return (
    <div className="flex items-center gap-2 rounded-lg bg-brand-main-800 py-2 pl-3 pr-2">
      <div className="min-w-0 flex-1">
        <div className="text-[11px] text-brand-main-400">{label}</div>
        <div {...(secret ? replayMask : {})} className="truncate font-mono text-xs text-brand-main-100">
          {shown}
        </div>
      </div>
      <CopyButton value={copy} onCopied={onCopied} />
    </div>
  )
}

// Something outside this page is awaited. It never promises "instant":
// signals can take a few seconds to reach the map.
export function Waiting({ children, live = true }: { children: ReactNode; live?: boolean }) {
  return (
    <div
      role="status"
      className="flex items-center gap-2.5 rounded-lg bg-brand-main-800 px-3 py-2.5 text-xs text-brand-main-100"
    >
      <span
        aria-hidden
        className={cn('size-[7px] shrink-0 rounded-full bg-[var(--es-info)]', live && 'ob-breathe')}
      />
      <span>{children}</span>
    </div>
  )
}

export function Seg<T extends string>({
  value,
  onChange,
  options,
  label,
}: {
  value: T
  onChange: (next: T) => void
  options: readonly { id: T; label: string }[]
  label: string
}) {
  return (
    <Tabs value={value} onValueChange={(v) => onChange(v as T)}>
      <SlidingTabsList aria-label={label} className={SEGMENTED_LIST_CLASS}>
        {options.map((o) => (
          <TabsTrigger key={o.id} value={o.id} className={cn(SEGMENTED_TRIGGER_CLASS, 'px-2.5 text-xs')}>
            {o.label}
          </TabsTrigger>
        ))}
      </SlidingTabsList>
    </Tabs>
  )
}

export function Tip({ children, className }: { children: ReactNode; className?: string }) {
  return <p className={cn('text-xs text-brand-main-400', className)}>{children}</p>
}

export function ErrorNote({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="es-tone-bad es-alert rounded-lg px-3 py-2 text-xs text-brand-main-50">
      {children}
    </p>
  )
}

// The numbered actions of a step.
export function Do({ children }: { children: ReactNode }) {
  return <ol className="m-0 mt-3 grid list-none gap-3 p-0 [counter-reset:do]">{children}</ol>
}

export function DoItem({ text, children }: { text: ReactNode; children?: ReactNode }) {
  return (
    <li className="grid grid-cols-[18px_minmax(0,1fr)] gap-2 [counter-increment:do]">
      <span
        aria-hidden
        className="mt-px grid size-[18px] place-items-center rounded-md bg-brand-main-800 text-[11px] font-semibold text-brand-main-100 before:content-[counter(do)]"
      />
      <div className="min-w-0">
        <div className="text-sm text-brand-main-50">{text}</div>
        {children ? <div className="mt-2 grid gap-2">{children}</div> : null}
      </div>
    </li>
  )
}

// A key with its middle hidden: enough to recognise, not enough to use.
export function maskKey(key: string): string {
  return key.length <= 14 ? '••••••••' : `${key.slice(0, 9)}••••${key.slice(-4)}`
}
