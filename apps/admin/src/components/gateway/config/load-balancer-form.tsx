import { Switch, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { type LoadBalancerConfig, LOAD_BALANCER_STRATEGIES, RATE_LIMIT_KEY_SOURCES } from './types'

interface LoadBalancerFormProps {
    config: LoadBalancerConfig
    onChange: (config: LoadBalancerConfig) => void
}

export function LoadBalancerForm({ config, onChange }: LoadBalancerFormProps) {
    const updateConfig = (updates: Partial<LoadBalancerConfig>) => {
        onChange({ ...config, ...updates })
    }

    return (
        <div className="space-y-6">
            {/* Enable Toggle */}
            <div className="flex items-center justify-between">
                <div>
                    <Label className="text-white">Enable Load Balancer</Label>
                    <p className="text-sm text-brand-main-200 mt-0.5">
                        Distribute requests across multiple providers
                    </p>
                </div>
                <Switch
                    checked={config.enabled}
                    onCheckedChange={(enabled) => updateConfig({ enabled })}
                />
            </div>

            {config.enabled && (
                <>
                    {/* Strategy */}
                    <div className="grid gap-2">
                        <Label className="text-white">Load Balancing Strategy</Label>
                        <Select
                            value={config.strategy}
                            onValueChange={(value) => updateConfig({ strategy: value })}
                        >
                            <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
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
                        <p className="text-xs text-brand-main-200">
                            How to distribute requests across providers
                        </p>
                    </div>

                    {/* Key Source */}
                    <div className="grid gap-2">
                        <Label className="text-white">Session Key</Label>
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
                            How to maintain session affinity
                        </p>
                    </div>
                </>
            )}
        </div>
    )
}
