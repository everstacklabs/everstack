/**
 * The box a sandbox is asked for in writing: the evs command or the Node,
 * Python and Go call, in its colours, with a way to copy it. The start page
 * (empty-start.tsx) and the full create page (create-page.tsx) both draw
 * their line in it, so the two read as one thing.
 *
 * The box only draws. Its caller owns the line and decides which pieces of
 * it can be pressed.
 */
import { type ReactNode } from 'react'
import { CircleHelp, Copy } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS, SlidingTabsList } from '@/components/layout/shell/sliding-tabs'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'
import { lineText } from './command-line'
import { useLineColors, type LineLang } from './line-colors'

const { Tabs, TabsTrigger } = ui

export const LANGS: { value: LineLang; label: string }[] = [
  { value: 'cli', label: 'evs CLI' },
  { value: 'node', label: 'Node' },
  { value: 'python', label: 'Python' },
  { value: 'go', label: 'Go' },
]

/**
 * Text a step quieter than the words it annotates. On the light theme the
 * faintest tiers wash out against paper, so there each sits one step darker.
 */
export const META = 'text-brand-main-400 light:text-brand-main-300'
export const FAINT = 'text-brand-main-450 light:text-brand-main-400'

/** A value in the line that can be pressed: dashed underline, quiet hover. */
export const LINE_TOKEN =
  'whitespace-nowrap rounded-sm text-brand-main-50 underline decoration-dashed decoration-[var(--es-edge-strong)] decoration-1 underline-offset-4 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] data-[state=open]:bg-[var(--es-press)]'

/** One piece of a line; `field` marks a piece that stands for a value. */
export interface BoxPart<Field extends string = string> {
  text: string
  field?: Field
}


/**
 * `text` in its colours, starting `start` characters into the line. Words
 * never break inside themselves when the command wraps (a flag would break at
 * its own hyphens otherwise); within a word, each run of one colour is a span.
 */
export function painted(text: string, start: number, colors: (string | undefined)[] | null): ReactNode {
  let offset = start
  return text.split(/(\s+)/).map((word, at) => {
    const from = offset
    offset += word.length
    if (!/\S/.test(word)) return word
    if (!colors) return <span key={at} className="whitespace-nowrap">{word}</span>
    const runs: ReactNode[] = []
    let runStart = 0
    for (let i = 1; i <= word.length; i += 1) {
      if (i === word.length || colors[from + i] !== colors[from + runStart]) {
        runs.push(
          <span key={runStart} style={{ color: colors[from + runStart] }}>
            {word.slice(runStart, i)}
          </span>,
        )
        runStart = i
      }
    }
    return <span key={at} className="whitespace-nowrap">{runs}</span>
  })
}

/** Puts the line on the clipboard, and says so. */
export function copyLine(parts: BoxPart[], lang: LineLang) {
  void navigator.clipboard
    .writeText(lineText(parts))
    .then(() => toast.success(lang === 'cli' ? 'Command copied' : 'Code copied'))
    .catch(() => toast.error('Copying did not work. Select the line and copy it by hand.'))
}

export function CommandBox<Field extends string>({
  lang,
  onLangChange,
  parts,
  token,
  note,
  className,
  codeClassName,
}: {
  lang: LineLang
  onLangChange: (lang: LineLang) => void
  parts: BoxPart<Field>[]
  /** Draws a value of the line as something to press. Without it the line is only text. */
  token?: (field: Field, text: ReactNode) => ReactNode
  /** A sentence under the line: what it cannot say. */
  note?: ReactNode
  className?: string
  codeClassName?: string
}) {
  const colors = useLineColors(lineText(parts), lang)
  let offset = 0
  const starts = parts.map((part) => {
    const start = offset
    offset += part.text.length
    return start
  })

  return (
    // On light the controls' surface is the paper the page is on, so the box
    // would be an outline around nothing: there it sits one fill deeper.
    <div className={cn('rounded-lg border border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] light:bg-brand-main-800', className)}>
      <div className="flex items-center justify-between gap-2 border-b border-[var(--es-edge)] px-2 py-1.5">
        <Tabs value={lang} onValueChange={(value) => onLangChange(value as LineLang)}>
          <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
            {LANGS.map((item) => (
              <TabsTrigger key={item.value} className={SEGMENTED_TRIGGER_CLASS} value={item.value}>
                {item.label}
              </TabsTrigger>
            ))}
          </SlidingTabsList>
        </Tabs>
        <QuietIconButton
          label={lang === 'cli' ? 'Copy command' : 'Copy code'}
          icon={<Copy aria-hidden className="size-3.5" />}
          onClick={() => copyLine(parts, lang)}
        />
      </div>
      {/* The command wraps so every value stays in reach; the code keeps its own lines. */}
      <div
        data-slot="sandbox-line"
        className={cn(
          'px-5 py-5 font-mono text-[15px] leading-7 text-brand-main-100',
          lang === 'cli' ? 'whitespace-pre-wrap break-words' : 'overflow-x-auto whitespace-pre [tab-size:4]',
          codeClassName,
        )}
      >
        {lang === 'cli' && <span aria-hidden className={cn('mr-2 select-none', FAINT)}>$</span>}
        {parts.map((part, index) => {
          const text = painted(part.text, starts[index], colors)
          return <span key={index}>{part.field && token ? token(part.field, text) : text}</span>
        })}
      </div>
      {note && (
        <p className={cn('flex items-start gap-2 border-t border-[var(--es-edge)] px-5 py-2 text-[12.5px] leading-[18px]', FAINT)}>
          <CircleHelp aria-hidden className="mt-0.5 size-3.5 shrink-0" />
          <span>{note}</span>
        </p>
      )}
    </div>
  )
}
