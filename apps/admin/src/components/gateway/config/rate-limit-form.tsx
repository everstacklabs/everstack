import { Switch, Label, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { type RateLimitConfig, RATE_LIMIT_KEY_SOURCES } from './types'

interface RateLimitFormProps {
    config: RateLimitConfig
    onChange: (config: RateLimitConfig) => void
}

export function RateLimitForm({ config, onChange }: RateLimitFormProps) {
    const updateConfig = (updates: Partial<RateLimitConfig>) => {
        onChange({ ...config, ...updates })
    }

    return (
        <div className="space-y-6">
            {/* Enable Toggle */}
            <div className="flex items-center justify-between">
                <div>
                    <Label className="text-white">Enable Rate Limiting</Label>
                    <p className="text-sm text-brand-main-200 mt-0.5">
                        Limit the number of requests per minute
                    </p>
                </div>
                <Switch
                    checked={config.enabled}
                    onCheckedChange={(enabled) => updateConfig({ enabled })}
                />
            </div>

            {config.enabled && (
                <>
                    {/* Requests Per Minute */}
                    <div className="grid gap-2">
                        <Label className="text-white">Requests Per Minute</Label>
                        <Input
                            type="number"
                            min={1}
                            value={config.requestsPerMinute}
                            onChange={(e) => updateConfig({ requestsPerMinute: parseInt(e.target.value) || 0 })}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                        />
                        <p className="text-xs text-brand-main-200">
                            Maximum number of requests allowed per minute
                        </p>
                    </div>

                    {/* Burst */}
                    <div className="grid gap-2">
                        <Label className="text-white">Burst Size</Label>
                        <Input
                            type="number"
                            min={1}
                            value={config.burst}
                            onChange={(e) => updateConfig({ burst: parseInt(e.target.value) || 0 })}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                        />
                        <p className="text-xs text-brand-main-200">
                            Maximum burst of requests allowed above the rate limit
                        </p>
                    </div>

                    {/* Key Source */}
                    <div className="grid gap-2">
                        <Label className="text-white">Rate Limit Key</Label>
                        <Select
                            value={config.keySource}
                            onValueChange={(value) => updateConfig({ keySource: value })}
                        >
                            <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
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
                        <p className="text-xs text-brand-main-200">
                            How to identify unique clients for rate limiting
                        </p>
                    </div>
                </>
            )}
        </div>
    )
}
