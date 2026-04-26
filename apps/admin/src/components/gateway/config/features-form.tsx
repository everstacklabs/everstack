import { Label, Switch } from '@everstack/ui/components'
import type { FeaturesConfig } from './types'

interface FeaturesFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// Only the toggles below are actually wired into gateway behaviour:
//   - Streaming → IsStreamingEnabled() in api.go + processors.go
//   - SSE      → IsSSEEnabled() in api.go (gates the SSE middleware)
// The other FeaturesConfig fields (embeddings, function_calling,
// response_caching, request_logging, health_checks, agents) currently
// store to the runtime_config row but no consumer reads them. They
// will return when their wiring lands — see docs/audits/runtime-config.md.
const WIRED_TOGGLES: {
  key: 'enableStreaming' | 'enableSse'
  label: string
  description: string
}[] = [
  {
    key: 'enableStreaming',
    label: 'Streaming',
    description: 'Allow streaming responses from LLM providers',
  },
  {
    key: 'enableSse',
    label: 'Server-Sent Events (SSE)',
    description: 'Use SSE format for streaming responses',
  },
]

export function FeaturesForm({ config, onChange }: FeaturesFormProps) {
  const updateBoolean = (key: 'enableStreaming' | 'enableSse', value: boolean) => {
    onChange({ ...config, [key]: value })
  }

  return (
    <div>
      {WIRED_TOGGLES.map(({ key, label, description }) => (
        <div
          key={key}
          className="flex items-center justify-between py-2.5 border-b border-brand-main-600/30 last:border-0"
        >
          <div>
            <Label className="text-white text-sm">{label}</Label>
            <p className="text-xs text-brand-main-200 mt-0.5">{description}</p>
          </div>
          <Switch
            checked={(config[key] as boolean) ?? false}
            onCheckedChange={(checked) => updateBoolean(key, checked)}
          />
        </div>
      ))}
      <p className="text-[11px] text-brand-main-300 mt-3 leading-relaxed">
        More feature toggles will return as their gateway wiring lands.
      </p>
    </div>
  )
}
