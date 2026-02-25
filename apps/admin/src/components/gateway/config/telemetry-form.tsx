import {
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Slider,
  Switch,
} from '@everstack/ui/components'
import { type TelemetryConfig, TELEMETRY_GRANULARITIES, TELEMETRY_TRACE_METADATA } from './types'

interface TelemetryFormProps {
  config: TelemetryConfig
  onChange: (config: TelemetryConfig) => void
}

const TRACE_OPTION_KEYS = Object.keys(TELEMETRY_TRACE_METADATA) as Array<
  keyof typeof TELEMETRY_TRACE_METADATA
>

function Field({
  label,
  hint,
  children,
}: {
  label: string
  hint?: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col">
      <Label className="text-brand-main-300 text-xs mb-1.5">{label}</Label>
      {children}
      {hint ? (
        <p className="text-[11px] text-brand-main-300 mt-1.5">{hint}</p>
      ) : (
        <div className="h-[18px]" />
      )}
    </div>
  )
}

export function TelemetryForm({ config, onChange }: TelemetryFormProps) {
  const updateConfig = (updates: Partial<TelemetryConfig>) => {
    onChange({ ...config, ...updates })
  }

  const samplingRate = Number(config.samplingRate ?? 0)

  return (
    <div>
      {/* Enable Toggle */}
      <div className="flex items-center justify-between py-2.5">
        <div>
          <Label className="text-white text-sm">Enable Telemetry</Label>
          <p className="text-xs text-brand-main-200 mt-0.5">
            Export traces and metrics via OpenTelemetry
          </p>
        </div>
        <Switch
          checked={config.enabled}
          onCheckedChange={(enabled) => updateConfig({ enabled })}
        />
      </div>

      {config.enabled && (
        <>
          {/* Sampling & Granularity */}
          <div className="grid grid-cols-2 gap-4 pt-2">
            <Field label="Sampling Rate" hint="Percentage of requests to trace">
              <div className="flex items-center gap-3 h-9">
                <Slider
                  value={[samplingRate * 100]}
                  onValueChange={([value]) =>
                    updateConfig({ samplingRate: value / 100 })
                  }
                  min={0}
                  max={100}
                  step={1}
                  className="flex-1"
                />
                <span className="text-xs text-brand-main-100 font-mono w-8 text-right shrink-0">
                  {(samplingRate * 100).toFixed(0)}%
                </span>
              </div>
            </Field>
            <Field label="Trace Granularity" hint="Level of detail in traces">
              <Select
                value={config.granularity}
                onValueChange={(value) => updateConfig({ granularity: value })}
              >
                <SelectTrigger className="w-full bg-brand-main-700/50 border-brand-main-500 text-white">
                  <SelectValue placeholder="Select granularity" />
                </SelectTrigger>
                <SelectContent>
                  {TELEMETRY_GRANULARITIES.map((option) => (
                    <SelectItem key={option.value} value={option.value}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </Field>
          </div>

          {/* Collector Settings */}
          <div className="grid grid-cols-2 gap-4 mt-2">
            <Field label="Collector URL" hint="OpenTelemetry collector endpoint">
              <Input
                value={config.collectorUrl ?? ''}
                onChange={(e) =>
                  updateConfig({ collectorUrl: e.target.value })
                }
                placeholder="localhost:4317"
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </Field>
            <Field label="Service Name" hint="Service name for traces">
              <Input
                value={config.serviceName ?? ''}
                onChange={(e) =>
                  updateConfig({ serviceName: e.target.value })
                }
                placeholder="everstack-gateway"
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </Field>
          </div>

          {/* Trace Options */}
          <div className="border-t border-brand-main-600/30 pt-2 mt-2">
            {TRACE_OPTION_KEYS.map((key) => {
              const metadata = TELEMETRY_TRACE_METADATA[key]
              const value = config[key as keyof TelemetryConfig] ?? false

              return (
                <div
                  key={key}
                  className="flex items-center justify-between py-2.5 border-b border-brand-main-600/30 last:border-0"
                >
                  <div>
                    <Label className="text-white text-sm">{metadata.label}</Label>
                    <p className="text-xs text-brand-main-200 mt-0.5">
                      {metadata.description}
                    </p>
                  </div>
                  <Switch
                    checked={value as boolean}
                    onCheckedChange={(checked) =>
                      updateConfig({ [key]: checked })
                    }
                  />
                </div>
              )
            })}
          </div>
        </>
      )}
    </div>
  )
}
