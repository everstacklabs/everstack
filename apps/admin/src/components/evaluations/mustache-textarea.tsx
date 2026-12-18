import { useRef } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import { renderTemplate, templateVariableClass } from './template-textarea'

// Mustache-highlighting textarea. A transparent <textarea> sits over a
// highlight layer that re-renders the same text with {{vars}} emphasized
// using the console theme. The real textarea handles caret, selection and undo.

const SHARED_TEXT =
  'w-full font-mono text-xs leading-[1.6] whitespace-pre-wrap break-words'

const DEFAULT_VARS = [
  'input',
  'output',
  'expected_output',
  'context',
  'metadata',
]

export function MustacheTextarea({
  value,
  onChange,
  placeholder,
  rows = 8,
  vars = DEFAULT_VARS,
  showVarChips = true,
  className,
}: {
  value: string
  onChange: (value: string) => void
  placeholder?: string
  rows?: number
  vars?: string[]
  showVarChips?: boolean
  className?: string
}) {
  const taRef = useRef<HTMLTextAreaElement>(null)
  const highlightRef = useRef<HTMLDivElement>(null)

  const syncScroll = () => {
    if (highlightRef.current && taRef.current) {
      highlightRef.current.scrollTop = taRef.current.scrollTop
      highlightRef.current.scrollLeft = taRef.current.scrollLeft
    }
  }

  const insertVar = (name: string) => {
    const ta = taRef.current
    const token = `{{${name}}}`
    if (!ta) {
      onChange(value + token)
      return
    }
    const start = ta.selectionStart ?? value.length
    const end = ta.selectionEnd ?? value.length
    const next = value.slice(0, start) + token + value.slice(end)
    onChange(next)
    requestAnimationFrame(() => {
      ta.focus()
      const pos = start + token.length
      ta.setSelectionRange(pos, pos)
    })
  }

  return (
    <div>
      <div
        className={cn(
          'relative rounded border border-brand-main-700 bg-brand-main-950 light:border-brand-main-200 light:bg-white',
          className,
        )}
      >
        <div
          ref={highlightRef}
          aria-hidden
          {...replayMask}
          className={cn(
            SHARED_TEXT,
            'pointer-events-none absolute inset-0 overflow-hidden px-3 py-2 text-white/85 light:text-black/85',
          )}
        >
          {renderTemplate(value)}
        </div>
        <textarea
          ref={taRef}
          value={value}
          placeholder={placeholder}
          rows={rows}
          spellCheck={false}
          onScroll={syncScroll}
          onChange={(e) => onChange(e.target.value)}
          className={cn(
            SHARED_TEXT,
            'relative resize-y bg-transparent px-3 py-2 text-transparent caret-white outline-none placeholder:text-white/25 light:caret-black light:placeholder:text-black/30',
          )}
        />
      </div>
      {showVarChips && (
        <div className="mt-1.5 flex flex-wrap items-center gap-1">
          <span className="text-[11px] text-brand-main-300">Insert</span>
          {vars.map((v) => (
            <button
              key={v}
              type="button"
              onClick={() => insertVar(v)}
              className={`${templateVariableClass} px-1.5 py-0.5 text-[10px] transition-colors hover:bg-[var(--es-press)]`}
            >
              {`{{${v}}}`}
            </button>
          ))}
        </div>
      )}
    </div>
  )
}
