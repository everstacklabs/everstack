import {
  useRef,
  type ComponentProps,
  type ReactNode,
  type Ref,
  type UIEvent,
} from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'

// Template variables ({{input}}) are drawn in the template-syntax colour so a
// prompt's variables never read as prose. The textarea stays real (caret,
// selection, undo, resize); a highlight layer under it repeats the same text
// with the variables marked. Both layers share every metric that affects
// wrapping, and only colour and background change on a variable, so the
// layers never drift apart.

const TOKEN = /(\{\{\s*[\w.]+\s*\}\})/g

/** Classes for a variable shown outside a textarea (an insert chip, a list). */
export const templateVariableClass =
  'font-mono text-[var(--es-template-var)] bg-[var(--es-template-soft)] rounded-sm'

export function renderTemplate(value: string): ReactNode[] {
  const out: ReactNode[] = []
  value.split(TOKEN).forEach((part, i) => {
    if (i % 2 === 1) {
      const open = part.match(/^\{\{\s*/)?.[0] ?? '{{'
      const close = part.match(/\s*\}\}$/)?.[0] ?? '}}'
      out.push(
        <span key={i} className="rounded-sm bg-[var(--es-template-soft)]">
          <span className="text-[var(--es-template-brace)]">{open}</span>
          <span className="text-[var(--es-template-var)]">
            {part.slice(open.length, part.length - close.length)}
          </span>
          <span className="text-[var(--es-template-brace)]">{close}</span>
        </span>,
      )
    } else if (part) {
      out.push(<span key={i}>{part}</span>)
    }
  })
  // Keeps the layer as tall as the textarea when the text ends in a newline.
  out.push(<span key="tail">{'\n'}</span>)
  return out
}

type Props = Omit<ComponentProps<'textarea'>, 'value'> & {
  value: string
  ref?: Ref<HTMLTextAreaElement>
  /**
   * Classes for both layers: font, size, line height and padding. They must
   * match, or the highlight drifts from the caret.
   */
  textClassName: string
  /** Classes for the frame around both layers. */
  frameClassName?: string
  /** False draws variables as plain text (templating turned off). */
  highlight?: boolean
}

export function TemplateTextarea({
  value,
  ref,
  textClassName,
  frameClassName,
  highlight = true,
  className,
  onScroll,
  ...props
}: Props) {
  const layer = useRef<HTMLDivElement>(null)
  const syncScroll = (event: UIEvent<HTMLTextAreaElement>) => {
    if (layer.current) {
      layer.current.scrollTop = event.currentTarget.scrollTop
      layer.current.scrollLeft = event.currentTarget.scrollLeft
    }
    onScroll?.(event)
  }
  return (
    <div className={cn('relative', frameClassName)}>
      <div
        ref={layer}
        aria-hidden
        {...replayMask}
        className={cn(
          'pointer-events-none absolute inset-0 overflow-hidden whitespace-pre-wrap break-words text-brand-main-50',
          textClassName,
        )}
      >
        {highlight ? renderTemplate(value) : `${value}\n`}
      </div>
      <textarea
        ref={ref}
        value={value}
        spellCheck={false}
        onScroll={syncScroll}
        {...props}
        className={cn(
          'relative block w-full whitespace-pre-wrap break-words bg-transparent text-transparent caret-brand-main-50 outline-none',
          textClassName,
          className,
        )}
      />
    </div>
  )
}
