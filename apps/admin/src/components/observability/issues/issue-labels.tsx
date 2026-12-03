import { useMemo, useRef, useState, type KeyboardEvent } from 'react'
import { ui } from '@everstack/ui'
import { Plus, Tag, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { useIssueLabelMutation, useIssueLabels } from '@/hooks/observability/use-issues'
import { MAX_LABELS, labelSuggestions, normalizeLabel } from './model'

const { Input, Popover, PopoverContent, PopoverTrigger, Tooltip } = ui

const CHIP =
  'inline-flex h-5 max-w-44 items-center gap-1 rounded border border-brand-main-600 bg-brand-main-800/60 px-1.5 font-mono text-[10px] text-white/70 light:text-black/70'

/**
 * A workspace label. With onRemove it carries its own remove button.
 * Labels are customer text, so the hover hint is a Tooltip and the remove
 * button is named by visually hidden text: session replay records
 * attributes verbatim but masks text.
 */
export function LabelChip({
  label,
  onRemove,
  disabled,
  tooltip = true,
}: {
  label: string
  onRemove?: () => void
  disabled?: boolean
  /** Off when a parent shows one tooltip for a group of chips. */
  tooltip?: boolean
}) {
  const chip = (
    <span className={CHIP}>
      <span className="truncate">{label}</span>
      {onRemove && (
        <button
          type="button"
          onClick={onRemove}
          disabled={disabled}
          className="-mr-0.5 shrink-0 rounded text-white/40 hover:text-white/80 disabled:opacity-40 light:text-black/40 light:hover:text-black/80"
        >
          <X className="size-3" aria-hidden />
          <span className="sr-only">Remove label {label}</span>
        </button>
      )}
    </span>
  )
  if (!tooltip) return chip
  return (
    <Tooltip content={label} side="bottom">
      {chip}
    </Tooltip>
  )
}

/** Labels on a list row: the first few, then "+N". */
export function RowLabels({ labels, max = 3 }: { labels: readonly string[]; max?: number }) {
  if (!labels.length) return null
  const shown = labels.slice(0, max)
  return (
    <Tooltip content={labels.join(', ')} side="bottom" align="start">
      <span className="flex min-w-0 shrink items-center gap-1">
        {shown.map((l) => (
          <LabelChip key={l} label={l} tooltip={false} />
        ))}
        {labels.length > max && <span className="shrink-0 text-[10px] text-white/35 light:text-black/35">+{labels.length - max}</span>}
      </span>
    </Tooltip>
  )
}

/**
 * The detail header's labels: chips with remove, and "Add label" opening a
 * field that autocompletes from the workspace's labels (most used first).
 * Enter adds the highlighted suggestion, or the typed text when it is a
 * valid label.
 */
export function IssueLabelsEditor({ fingerprint, labels }: { fingerprint: string; labels: readonly string[] }) {
  const [open, setOpen] = useState(false)
  const [text, setText] = useState('')
  const [active, setActive] = useState(0)
  const inputRef = useRef<HTMLInputElement>(null)
  const workspace = useIssueLabels({ enabled: open })
  const add = useIssueLabelMutation('add')
  const remove = useIssueLabelMutation('remove')

  const typed = normalizeLabel(text)
  const suggestions = useMemo(
    () => labelSuggestions(workspace.data?.labels ?? [], labels, text),
    [workspace.data, labels, text],
  )
  // Existing labels come first, so Enter completes one; creating the typed
  // label is the last option.
  const options = typed && !labels.includes(typed) && !suggestions.includes(typed) ? [...suggestions, typed] : suggestions
  const counts = new Map((workspace.data?.labels ?? []).map((l) => [l.label, Number(l.count)]))
  const full = labels.length >= MAX_LABELS
  const invalid = text.trim() !== '' && !typed

  const submit = (label: string | undefined) => {
    if (!label || labels.includes(label) || full) return
    add.mutate(
      { fingerprint, label },
      {
        onSuccess: () => {
          setText('')
          setActive(0)
          inputRef.current?.focus()
        },
      },
    )
  }

  const onKeyDown = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault()
      setActive((i) => Math.min(i + 1, Math.max(options.length - 1, 0)))
    } else if (e.key === 'ArrowUp') {
      e.preventDefault()
      setActive((i) => Math.max(i - 1, 0))
    } else if (e.key === 'Enter') {
      e.preventDefault()
      submit(options[active] ?? typed)
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-1.5" aria-label="Labels">
      <Tag className="size-3 text-white/35 light:text-black/35" />
      {labels.map((l) => (
        <LabelChip
          key={l}
          label={l}
          disabled={remove.isPending}
          onRemove={() => remove.mutate({ fingerprint, label: l })}
        />
      ))}
      <Popover
        open={open}
        onOpenChange={(o) => {
          setOpen(o)
          if (!o) {
            setText('')
            setActive(0)
          }
        }}
      >
        <PopoverTrigger asChild>
          <button
            type="button"
            disabled={full}
            title={full ? 'An issue can have at most 10 labels' : undefined}
            className="inline-flex h-5 items-center gap-1 rounded border border-dashed border-brand-main-600 px-1.5 text-[10px] text-white/45 hover:border-brand-main-500 hover:text-white/75 disabled:opacity-40 light:text-black/45 light:hover:text-black/75"
          >
            <Plus className="size-3" />
            {labels.length ? 'Label' : 'Add label'}
          </button>
        </PopoverTrigger>
        <PopoverContent align="start" className="w-64 border-brand-main-600 bg-brand-main-900 p-2">
          <Input
            ref={inputRef}
            autoFocus
            value={text}
            maxLength={60}
            placeholder="Find or create a label"
            aria-label="Label"
            aria-invalid={invalid || undefined}
            onChange={(e) => {
              setText(e.target.value)
              setActive(0)
            }}
            onKeyDown={onKeyDown}
            className="h-8 border-brand-main-600 bg-brand-main-800/50 font-mono text-xs text-white light:text-brand-main-50"
          />
          <div className="mt-1.5 max-h-56 overflow-auto" role="listbox" aria-label="Label suggestions">
            {options.map((l, i) => (
              <button
                key={l}
                type="button"
                role="option"
                aria-selected={i === active}
                onMouseEnter={() => setActive(i)}
                onClick={() => submit(l)}
                disabled={add.isPending}
                className={cn(
                  'flex w-full items-center justify-between gap-2 rounded px-2 py-1 text-left font-mono text-[11px] text-white/75 light:text-black/75',
                  i === active && 'bg-brand-secondary-600/20 text-brand-secondary-300',
                )}
              >
                <span className="truncate">{l}</span>
                <span className="shrink-0 font-sans text-[10px] text-white/35 light:text-black/35">
                  {counts.has(l) ? `${counts.get(l)} ${counts.get(l) === 1 ? 'issue' : 'issues'}` : 'New label'}
                </span>
              </button>
            ))}
            {options.length === 0 && (
              <div className="px-2 py-1.5 text-[11px] text-white/40 light:text-black/40">
                {invalid
                  ? 'Use lowercase letters, digits and . _ : -, up to 40 characters.'
                  : workspace.isPending
                    ? 'Loading labels…'
                    : 'Type to create a label.'}
              </div>
            )}
          </div>
        </PopoverContent>
      </Popover>
    </div>
  )
}
