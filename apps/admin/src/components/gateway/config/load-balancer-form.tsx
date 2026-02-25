import {
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@everstack/ui/components'
import { type LoadBalancerConfig, LOAD_BALANCER_STRATEGIES, RATE_LIMIT_KEY_SOURCES } from './types'

interface LoadBalancerFormProps {
  config: LoadBalancerConfig
  onChange: (config: LoadBalancerConfig) => void
}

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

export function LoadBalancerForm({ config, onChange }: LoadBalancerFormProps) {
  const updateConfig = (updates: Partial<LoadBalancerConfig>) => {
    onChange({ ...config, ...updates })
  }

  return (
    <div>
      {/* Enable Toggle */}
      <div className="flex items-center justify-between py-2.5">
        <div>
          <Label className="text-white text-sm">Enable Load Balancer</Label>
          <p className="text-xs text-brand-main-200 mt-0.5">
            Distribute requests across multiple providers
          </p>
        </div>
        <Switch
          checked={config.enabled}
          onCheckedChange={(enabled) => updateConfig({ enabled })}
        />
      </div>

      {config.enabled && (
        <div className="grid grid-cols-2 gap-4">
          <Field label="Strategy" hint="How to distribute requests across providers">
            <Select
              value={config.strategy}
              onValueChange={(value) => updateConfig({ strategy: value })}
            >
              <SelectTrigger className="w-full bg-brand-main-700/50 border-brand-main-500 text-white">
                <SelectValue placeholder="Select strategy" />
              </SelectTrigger>
              <SelectContent>
                {LOAD_BALANCER_STRATEGIES.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <Field label="Session Key" hint="How to maintain session affinity">
            <Select
              value={config.keySource}
              onValueChange={(value) => updateConfig({ keySource: value })}
            >
              <SelectTrigger className="w-full bg-brand-main-700/50 border-brand-main-500 text-white">
                <SelectValue placeholder="Select key source" />
              </SelectTrigger>
              <SelectContent>
                {RATE_LIMIT_KEY_SOURCES.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {option.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
        </div>
      )}
    </div>
  )
}
