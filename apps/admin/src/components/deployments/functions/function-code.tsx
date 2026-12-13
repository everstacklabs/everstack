import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { useTheme } from '@everstack/ui/components'
import { loadCodeTokenizer, type CodeTokenizer } from '@/lib/shiki'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'

// Keep very large pastes and run payloads editable as plain text. Building a
// syntax tree and thousands of spans on every keystroke can stall the page.
const HIGHLIGHT_LIMIT = 50_000

function useHighlight(text: string, language?: string) {
  const { resolvedTheme } = useTheme()
  const mode = resolvedTheme === 'light' ? 'light' : 'dark'
  const [ready, setReady] = useState<{ language: string; mode: string; tokenize: CodeTokenizer }>()
  const lang = text.length <= HIGHLIGHT_LIMIT ? language : undefined

  useEffect(() => {
    if (!lang) return
    let current = true
    void loadCodeTokenizer(lang, mode).then((tokenize) => {
      if (current && tokenize) setReady({ language: lang, mode, tokenize })
    })
    return () => { current = false }
  }, [lang, mode])

  return useMemo(() => {
    if (!text || !ready || ready.language !== lang || ready.mode !== mode) return null
    const tokens = ready.tokenize(text)
    if (!tokens) return null

    // Keep whitespace, Unicode and literal markup exactly as typed. Only color
    // may vary between tokens, since a different font or weight moves the caret.
    const spans: ReactNode[] = []
    let offset = 0
    for (const line of tokens) {
      for (const token of line) {
        if (!token.content) continue
        if (token.offset > offset) spans.push(text.slice(offset, token.offset))
        spans.push(<span key={token.offset} style={{ color: token.color }}>{token.content}</span>)
        offset = token.offset + token.content.length
      }
    }
    if (offset < text.length) spans.push(text.slice(offset))
    return spans
  }, [lang, mode, ready, text])
}

export function SyntaxText({ text, language }: { text: string; language?: string }) {
  const colored = useHighlight(text, language)
  return <code {...replayMask}>{colored ?? text}</code>
}

interface CodeInputProps {
  value: string
  onChange: (value: string) => void
  language?: string
  label?: string
  id?: string
  disabled?: boolean
  placeholder?: string
  file?: string
  /** A workspace can supply its own file toolbar above the numbered editor. */
  embedded?: boolean
  example?: string
  rows: number
}

/** The native textarea owns editing, selection, undo, resizing and scrolling.
 * Its mirror and the line numbers never take focus or receive pointer events. */
export function CodeInput({ value, onChange, language, label, id, disabled, placeholder, file, example, rows, embedded }: CodeInputProps) {
  const input = useRef<HTMLTextAreaElement>(null)
  const mirror = useRef<HTMLDivElement>(null)
  const gutter = useRef<HTMLDivElement>(null)
  const [composing, setComposing] = useState(false)
  const preview = !value && !!example
  // Browsers normalize line endings in textarea.value, including pasted CRLF.
  const text = (value || example || '').replace(/\r\n?/g, '\n')
  const colored = useHighlight(text, language)
  const showMirror = !composing && (preview || !!colored)
  const numbered = !!file && text.length <= HIGHLIGHT_LIMIT
  const lines = numbered ? text.split('\n').length : 0
  const numbers = useMemo(() => Array.from({ length: lines }, (_, i) => i + 1).join('\n'), [lines])

  const sync = () => {
    if (!input.current) return
    const { scrollTop, scrollLeft } = input.current
    if (mirror.current) mirror.current.style.transform = `translate(${-scrollLeft}px, ${-scrollTop}px)`
    if (gutter.current) gutter.current.style.transform = `translateY(${-scrollTop}px)`
  }
  useLayoutEffect(sync, [text, showMirror])

  // When the gutter is hidden, soft-wrap both layers at exactly the same
  // width. This keeps long signatures visible without altering copied code.
  const metrics = 'w-full whitespace-pre px-3 py-2.5 font-mono [font-variant-ligatures:none] @max-[24rem]/editor:whitespace-pre-wrap @max-[24rem]/editor:wrap-anywhere'
  return (
    <div
      {...replayMask}
      className={cn(
        '@container/editor min-w-0 overflow-hidden rounded-md border border-[var(--es-edge)] bg-brand-main-950 text-brand-main-100 focus-within:shadow-[var(--es-focus-edge)]',
        embedded && 'rounded-none border-0 focus-within:shadow-none focus-within:ring-1 focus-within:ring-inset focus-within:ring-[var(--es-focus)]',
        disabled && 'opacity-60',
      )}
    >
      {file && !embedded && (
        <div className="flex h-8 items-center justify-between gap-2 border-b border-[var(--es-edge)] bg-[var(--es-hover)] px-3 text-xs">
          <span className="min-w-0 truncate font-mono text-brand-main-200">{file}</span>
          {preview ? (
            <button
              type="button"
              disabled={disabled}
              className="rounded text-brand-main-100 hover:underline focus-visible:outline-2 focus-visible:outline-[var(--es-focus)]"
              onClick={() => {
                onChange(example)
                input.current?.focus()
              }}
            >
              Use example
            </button>
          ) : (
            <span className="shrink-0 text-brand-main-400">{lines > 0 && `${lines} ${lines === 1 ? 'line' : 'lines'}`}</span>
          )}
        </div>
      )}
      <div className={cn('flex min-w-0 font-mono', file ? 'text-[14px] leading-[22px]' : 'text-[13px] leading-5')} style={{ tabSize: language === 'python' ? 4 : 2 }}>
        {numbered && (
          <div
            aria-hidden
            className={cn(
              'relative shrink-0 overflow-hidden border-r border-[var(--es-edge)] text-brand-main-400 select-none @max-[24rem]/editor:hidden',
              preview && '@max-[38rem]/editor:hidden',
            )}
            style={{ width: `calc(${Math.max(2, String(lines).length)}ch + 1.25rem)` }}
          >
            <div ref={gutter} className="absolute inset-0 py-2.5 pr-2.5 text-right whitespace-pre">{numbers}</div>
          </div>
        )}
        <div className="relative min-w-0 flex-1 overflow-hidden">
          {showMirror && (
            <div
              ref={mirror}
              aria-hidden
              className={cn(
                metrics,
                'pointer-events-none absolute inset-0 select-none forced-colors:hidden',
                // The empty textarea cannot scroll even on wide screens.
                preview && 'whitespace-pre-wrap wrap-anywhere opacity-80',
              )}
            >
              {colored ?? text}
            </div>
          )}
          <textarea
            ref={input}
            id={id}
            aria-label={label}
            aria-placeholder={example}
            placeholder={placeholder}
            disabled={disabled}
            rows={rows}
            wrap="soft"
            value={value}
            onChange={(e) => onChange(e.target.value)}
            onScroll={sync}
            onCompositionStart={() => setComposing(true)}
            onCompositionEnd={() => setComposing(false)}
            autoCapitalize="off"
            autoComplete="off"
            autoCorrect="off"
            spellCheck={false}
            className={cn(
              metrics,
              'relative block min-h-16 resize-y border-0 @max-[24rem]/editor:scrollbar-hide bg-transparent caret-brand-main-50 outline-none placeholder:text-brand-main-400 selection:bg-brand-main-50/20',
              showMirror && 'text-transparent forced-colors:text-[CanvasText]',
            )}
          />
        </div>
      </div>
    </div>
  )
}
