import { ui } from '@everstack/ui'
import { useId } from 'react'
import type { ModelParameter } from '@everstack/proto/everstack/providers/providers_pb'

const { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

export const PARAMETER_DESCRIPTIONS: Record<string, string> = {
  max_output_tokens: 'Caps generated output for this model.',
  temperature: 'Controls sampling randomness. Leave unset to use the provider default.',
  top_p: 'Samples from the smallest set of tokens covering this probability.',
  top_k: 'Samples only from this many highest-probability tokens.',
  frequency_penalty: 'Penalises tokens the more often they have appeared.',
  presence_penalty: 'Penalises tokens that have appeared at all.',
  seed: 'Asks the provider to make sampling repeatable. Best effort, not a guarantee.',
  verbosity: 'Hints how expansive the answer should be, without capping length.',
  reasoning_effort: 'Trades latency and cost for deeper reasoning.',
  reasoning_budget_tokens: 'Sets the maximum token budget used for internal reasoning.',
  reasoning_enabled: 'Turns the model’s internal reasoning on or off.',
}

const UNSET = '__default__'

interface ParameterControlProps {
  parameter: ModelParameter
  value: string
  onChange: (value?: string) => void
  /** What an unset control falls back to, e.g. "Provider default". */
  fallbackLabel: string
  /** Shown on the badge when a value is set. */
  setLabel: string
}

/**
 * One catalog-described request parameter. Both tiers of the Parameters tab
 * render through this, so a control looks and behaves the same whether it is a
 * provider-wide default or a per-model override.
 */
export function ParameterControl({ parameter, value, onChange, fallbackLabel, setLabel }: ParameterControlProps) {
  const id = useId()
  const base = PARAMETER_DESCRIPTIONS[parameter.key] ?? `Leave unset to use ${fallbackLabel.toLowerCase()}.`
  const description = parameter.requiresStreaming
    ? `${base} This setting requires streaming requests for this model.`
    : base

  return (
    <div className="grid gap-3 border-t border-[var(--es-edge)] pt-4 sm:grid-cols-[minmax(0,1fr)_12rem]">
      <div>
        <Label htmlFor={id} className="text-sm text-brand-main-100">
          {parameter.displayName}
        </Label>
        <p className="mt-1 text-xs leading-5 text-brand-main-300">{description}</p>
        {value && <p className="mt-1 text-xs text-brand-main-200">{setLabel}</p>}
      </div>
      {parameter.type === 'enum' || parameter.type === 'boolean' ? (
        <Select value={value || UNSET} onValueChange={(next) => onChange(next === UNSET ? undefined : next)}>
          <SelectTrigger id={id} className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value={UNSET}>{fallbackLabel}</SelectItem>
            {parameter.type === 'boolean' ? (
              <>
                <SelectItem value="true">Enabled</SelectItem>
                <SelectItem value="false">Disabled</SelectItem>
              </>
            ) : (
              parameter.options.map((option) => (
                <SelectItem key={option} value={option} className="capitalize">
                  {option}
                </SelectItem>
              ))
            )}
          </SelectContent>
        </Select>
      ) : (
        <div className="space-y-1.5">
          <Input
            type="number"
            value={value}
            min={parameter.hasMinValue ? parameter.minValue : undefined}
            max={parameter.hasMaxValue ? parameter.maxValue : undefined}
            step={parameter.type === 'integer' ? 1 : 0.1}
            placeholder={fallbackLabel}
            onChange={(event) => onChange(event.target.value)}
            id={id}
          />
          {(parameter.hasMinValue || parameter.hasMaxValue) && (
            <p className="text-[11px] text-brand-main-300">
              {parameter.hasMinValue ? parameter.minValue.toLocaleString() : 'No minimum'} –{' '}
              {parameter.hasMaxValue ? parameter.maxValue.toLocaleString() : 'No maximum'}
            </p>
          )}
        </div>
      )}
    </div>
  )
}
