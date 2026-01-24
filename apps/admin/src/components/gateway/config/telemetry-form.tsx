import { Switch, Label, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Slider } from '@everstack/ui/components'
import { type TelemetryConfig, TELEMETRY_GRANULARITIES, TELEMETRY_TRACE_METADATA } from './types'

interface TelemetryFormProps {
    config: TelemetryConfig
    onChange: (config: TelemetryConfig) => void
}

// Trace option keys derived from the metadata
const TRACE_OPTION_KEYS = Object.keys(TELEMETRY_TRACE_METADATA) as Array<keyof typeof TELEMETRY_TRACE_METADATA>

export function TelemetryForm({ config, onChange }: TelemetryFormProps) {
    const updateConfig = (updates: Partial<TelemetryConfig>) => {
        onChange({ ...config, ...updates })
    }

    // Ensure sampling rate is a number for arithmetic operations
    const samplingRate = Number(config.samplingRate ?? 0)

    return (
        <div className="space-y-6">
            {/* Enable Toggle */}
            <div className="flex items-center justify-between">
                <div>
                    <Label className="text-white">Enable Telemetry</Label>
                    <p className="text-sm text-brand-main-200 mt-0.5">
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
                    {/* Sampling Rate */}
                    <div className="grid gap-3">
                        <div className="flex items-center justify-between">
                            <Label className="text-white">Sampling Rate</Label>
                            <span className="text-sm text-brand-main-100 font-mono">
                                {(samplingRate * 100).toFixed(0)}%
                            </span>
                        </div>
                        <Slider
                            value={[samplingRate * 100]}
                            onValueChange={([value]) => updateConfig({ samplingRate: value / 100 })}
                            min={0}
                            max={100}
                            step={1}
                            className="w-full"
                        />
                        <p className="text-xs text-brand-main-200">
                            Percentage of requests to trace (100% = all requests)
                        </p>
                    </div>

                    {/* Granularity */}
                    <div className="grid gap-2">
                        <Label className="text-white">Trace Granularity</Label>
                        <Select
                            value={config.granularity}
                            onValueChange={(value) => updateConfig({ granularity: value })}
                        >
                            <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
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
                    </div>

                    {/* Trace Options */}
                    <div className="space-y-3 pt-2 border-t border-brand-main-600/50">
                        <Label className="text-white text-sm">Trace Options</Label>

                        {TRACE_OPTION_KEYS.map((key) => {
                            const metadata = TELEMETRY_TRACE_METADATA[key]
                            const value = config[key as keyof TelemetryConfig] ?? false

                            return (
                                <div key={key} className="flex items-center justify-between">
                                    <div>
                                        <Label className="text-brand-main-100 font-normal">{metadata.label}</Label>
                                        <p className="text-xs text-brand-main-300">{metadata.description}</p>
                                    </div>
                                    <Switch
                                        checked={value as boolean}
                                        onCheckedChange={(checked) => updateConfig({ [key]: checked })}
                                    />
                                </div>
                            )
                        })}
                    </div>

                    {/* Collector Settings */}
                    <div className="space-y-4 pt-2 border-t border-brand-main-600/50">
                        <Label className="text-white text-sm">Collector Settings</Label>

                        <div className="grid gap-2">
                            <Label className="text-brand-main-100 font-normal">Collector URL</Label>
                            <Input
                                value={config.collectorUrl ?? ''}
                                onChange={(e) => updateConfig({ collectorUrl: e.target.value })}
                                placeholder="localhost:4317"
                                className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            />
                        </div>

                        <div className="grid gap-2">
                            <Label className="text-brand-main-100 font-normal">Service Name</Label>
                            <Input
                                value={config.serviceName ?? ''}
                                onChange={(e) => updateConfig({ serviceName: e.target.value })}
                                placeholder="everstack-gateway"
                                className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            />
                        </div>
                    </div>
                </>
            )}
        </div>
    )
}
