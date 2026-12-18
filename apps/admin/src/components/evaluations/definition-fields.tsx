import { type ReactNode } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import { ui } from '@everstack/ui'
import { Input } from '@everstack/ui/components'
import { PageViews } from '@/components/layout/shell/page-views'
import { scheduleParts } from './definition'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui
export const fieldClass =
  'h-8 border-[var(--es-edge-strong)] bg-transparent text-[13px] text-brand-main-100 shadow-none placeholder:text-brand-main-400'
export const fieldHint = 'text-xs leading-5 text-brand-main-300'
export const fieldRow = 'flex min-w-0 flex-wrap items-center gap-2'

export function FormRow({
  title,
  children,
}: {
  title: string
  children: ReactNode
}) {
  return (
    <section className="grid min-w-0 grid-cols-1 gap-2 border-b border-[var(--es-edge)] px-4 py-4 @[650px]:grid-cols-[8rem_minmax(0,1fr)] @[650px]:gap-4">
      <h2 className="pt-1.5 text-[13px] font-medium text-brand-main-50">
        {title}
      </h2>
      <div className="min-w-0 space-y-2">{children}</div>
    </section>
  )
}

export function Picker({
  value,
  onChange,
  options,
  placeholder,
  disabled,
  className,
}: {
  value: string
  onChange: (id: string) => void
  options: Array<{ id: string; label: string; disabled?: boolean }>
  placeholder: string
  disabled?: boolean
  className?: string
}) {
  return (
    <Select
      value={value}
      onValueChange={(v) => {
        if (v) onChange(v)
      }}
      disabled={disabled}
    >
      <SelectTrigger
        aria-label={placeholder}
        className={cn(
          fieldClass,
          'min-w-36 max-w-full w-fit gap-4 [&>span]:truncate',
          className,
        )}
      >
        <SelectValue placeholder={placeholder} />
      </SelectTrigger>
      <SelectContent className="es-floating max-h-72 max-w-[min(30rem,90vw)]">
        {options.map((opt) => (
          <SelectItem key={opt.id} value={opt.id} disabled={opt.disabled}>
            {opt.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export function Check({
  checked,
  onChange,
  children,
  disabled,
}: {
  checked: boolean
  onChange: (checked: boolean) => void
  children: ReactNode
  disabled?: boolean
}) {
  return (
    <label className="inline-flex min-h-7 min-w-0 cursor-pointer items-center gap-2 text-[13px] text-brand-main-100 has-[:disabled]:cursor-default">
      <input
        type="checkbox"
        className="size-3.5 shrink-0 rounded border-[var(--es-edge-strong)] accent-brand-main-50"
        disabled={disabled}
        checked={checked}
        onChange={(e) => onChange(e.target.checked)}
      />
      {children}
    </label>
  )
}

export type Timing = ReturnType<typeof scheduleParts> & {
  custom: string
  timezone: string
  enabled: boolean
}

export function TimingFields({
  value,
  set,
}: {
  value: Timing
  set: (value: Timing) => void
}) {
  const update = (next: Partial<Timing>) => set({ ...value, ...next })
  return (
    <FormRow title="Run it">
      <PageViews
        label="Run schedule"
        value={value.mode}
        onChange={(mode) =>
          update({
            mode,
            enabled: mode !== 'off' && (value.mode === 'off' || value.enabled),
          })
        }
        tabs={[
          { key: 'off', label: 'On demand' },
          { key: 'daily', label: 'Daily' },
          { key: 'weekdays', label: 'Weekdays' },
          { key: 'custom', label: 'Custom' },
        ]}
      />
      {value.mode !== 'off' && (
        <div className={fieldRow}>
          {value.mode === 'custom' ? (
            <Input
              aria-label="Cron expression"
              placeholder="0 2 * * 1-5"
              value={value.custom}
              onChange={(e) => update({ custom: e.target.value })}
              className={cn(fieldClass, 'w-44 font-mono')}
            />
          ) : (
            <Input
              aria-label="Time"
              type="time"
              value={value.time}
              onChange={(e) => update({ time: e.target.value })}
              className={cn(fieldClass, 'w-36')}
            />
          )}
          <Input
            aria-label="Time zone"
            placeholder="Europe/London"
            value={value.timezone}
            onChange={(e) => update({ timezone: e.target.value })}
            className={cn(fieldClass, 'w-44')}
          />
          <Check
            checked={value.enabled}
            onChange={(enabled) => update({ enabled })}
          >
            Schedule enabled
          </Check>
        </div>
      )}
      <p className={fieldHint}>
        {value.mode === 'custom'
          ? 'Use five cron fields and an IANA time zone. '
          : ''}
        You can also run this eval by hand or in CI.
      </p>
    </FormRow>
  )
}
