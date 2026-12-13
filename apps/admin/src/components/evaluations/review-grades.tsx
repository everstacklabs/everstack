import { ui } from '@everstack/ui'
import { cn } from '@everstack/utils/functions/cn'
import type { ScoreConfig } from '@/server/datasets'
import { fieldClass, fieldHint } from './definition-fields'
import { gradeEntry, gradeKind, shortcuts, type GradeDraft } from './review'

export function GradeField({
  config,
  draft,
  update,
  first,
  disabled,
}: {
  config: ScoreConfig
  draft?: GradeDraft
  update: (next: GradeDraft) => void
  first: boolean
  disabled: boolean
}) {
  const kind = gradeKind(config)
  const choices = shortcuts(config)
  const selected = gradeEntry(config, draft)?.value
  const invalid =
    draft?.value !== undefined && draft.value !== '' && selected === undefined
  const bounds = [config.minValue, config.maxValue]
  const caption =
    kind === 'boolean'
      ? 'Yes or no'
      : kind === 'categorical'
        ? 'Choose one'
        : bounds.every((v) => v !== undefined)
          ? bounds.join(' to ')
          : config.minValue !== undefined
            ? `At least ${config.minValue}`
            : config.maxValue !== undefined
              ? `Up to ${config.maxValue}`
              : 'Number'
  return (
    <fieldset
      disabled={disabled}
      className="min-w-0 space-y-2.5 border-b border-[var(--es-edge)] px-4 py-4 text-[13px]"
    >
      <legend className="sr-only">{config.name}</legend>
      <div className="flex items-baseline justify-between gap-2">
        <span className="min-w-0 break-words font-medium text-brand-main-50">
          {config.name}
        </span>
        <span className="shrink-0 text-xs text-brand-main-300">{caption}</span>
      </div>
      {config.description && (
        <p className={fieldHint + ' whitespace-pre-wrap break-words'}>
          {config.description}
        </p>
      )}
      <div
        className={
          kind === 'categorical'
            ? 'flex flex-col gap-1'
            : 'flex flex-wrap items-center gap-1'
        }
      >
        {choices.map((c) => (
          <button
            key={c.label}
            type="button"
            aria-pressed={selected === c.value}
            className={cn(
              'inline-flex min-h-8 min-w-9 items-center gap-2 rounded-md border px-2 py-1 text-[13px] outline-offset-2 transition-colors disabled:cursor-default',
              kind === 'categorical'
                ? 'justify-start text-left'
                : 'flex-1 justify-center',
              selected === c.value
                ? 'border-brand-main-200 bg-[var(--es-hover)] font-medium text-brand-main-50'
                : 'border-[var(--es-edge)] text-brand-main-200 enabled:hover:bg-[var(--es-hover)]',
            )}
            onClick={() => update({ value: c.value })}
          >
            {kind === 'categorical' && (
              <span
                className={cn(
                  'size-3 shrink-0 rounded-full',
                  selected === c.value
                    ? 'border-[4px] border-brand-main-50'
                    : 'border border-[var(--es-edge-strong)]',
                )}
              />
            )}
            <span className="min-w-0 break-words">{c.label}</span>
            {c.key && first && !disabled && (
              <kbd
                aria-hidden
                className="ml-auto shrink-0 text-[10px] uppercase text-brand-main-300"
              >
                {c.key}
              </kbd>
            )}
          </button>
        ))}
        {(kind === 'numeric' || !choices.length) && (
          <ui.Input
            type={kind === 'numeric' ? 'number' : 'text'}
            step={kind === 'numeric' ? 'any' : undefined}
            min={config.minValue}
            max={config.maxValue}
            aria-invalid={invalid}
            value={String(draft?.value ?? '')}
            onChange={(e) => update({ value: e.target.value })}
            placeholder={kind === 'numeric' ? 'Score' : 'Grade'}
            aria-label={kind === 'numeric' ? 'Numeric grade' : 'Category'}
            className={cn(
              fieldClass,
              choices.length ? 'w-20 min-w-16' : 'w-full',
            )}
          />
        )}
      </div>
      {invalid && (
        <p className="text-xs text-danger">
          Enter a valid grade within the allowed range.
        </p>
      )}
      {(!disabled || draft?.reason) && (
        <details open={!!draft?.reason || undefined} className={fieldHint}>
          <summary className="w-fit cursor-pointer hover:text-brand-main-100">
            {draft?.reason ? 'Reviewer note' : 'Add a note'}
          </summary>
          <ui.Textarea
            value={draft?.reason ?? ''}
            aria-label="Reviewer note"
            placeholder="What led to this grade?"
            rows={2}
            maxLength={8000}
            className={cn(fieldClass, 'mt-2 h-auto min-h-16 resize-y py-2')}
            onChange={(e) => update({ reason: e.target.value })}
          />
        </details>
      )}
    </fieldset>
  )
}
