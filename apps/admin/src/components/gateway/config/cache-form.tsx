import { Switch, Label, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { type CacheConfig, CACHE_TYPES } from './types'

interface CacheFormProps {
    config: CacheConfig
    onChange: (config: CacheConfig) => void
}

export function CacheForm({ config, onChange }: CacheFormProps) {
    const updateConfig = (updates: Partial<CacheConfig>) => {
        onChange({ ...config, ...updates })
    }

    return (
        <div className="space-y-6">
            {/* Enable Toggle */}
            <div className="flex items-center justify-between">
                <div>
                    <Label className="text-white">Enable Caching</Label>
                    <p className="text-sm text-brand-main-200 mt-0.5">
                        Cache responses to reduce API costs
                    </p>
                </div>
                <Switch
                    checked={config.enabled}
                    onCheckedChange={(enabled) => updateConfig({ enabled })}
                />
            </div>

            {config.enabled && (
                <>
                    {/* Cache Type */}
                    <div className="grid gap-2">
                        <Label className="text-white">Cache Type</Label>
                        <Select
                            value={config.type}
                            onValueChange={(value) => updateConfig({ type: value })}
                        >
                            <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
                                <SelectValue placeholder="Select cache type" />
                            </SelectTrigger>
                            <SelectContent>
                                {CACHE_TYPES.map((option) => (
                                    <SelectItem key={option.value} value={option.value}>
                                        {option.label}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>

                    {/* TTL */}
                    <div className="grid gap-2">
                        <Label className="text-white">TTL (Time-to-Live)</Label>
                        <Input
                            value={config.ttl}
                            onChange={(e) => updateConfig({ ttl: e.target.value })}
                            placeholder="10m"
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                        />
                        <p className="text-xs text-brand-main-200">
                            Cache duration (e.g., "10m", "1h", "24h")
                        </p>
                    </div>

                    {/* Memory-specific settings */}
                    {config.type === 'memory' && (
                        <div className="grid gap-2">
                            <Label className="text-white">Max Cache Size</Label>
                            <Input
                                type="number"
                                min={1000}
                                value={config.memoryMaxSize ?? 50000}
                                onChange={(e) => updateConfig({ memoryMaxSize: parseInt(e.target.value) || 50000 })}
                                className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            />
                            <p className="text-xs text-brand-main-200">
                                Maximum number of items to cache in memory
                            </p>
                        </div>
                    )}

                    {/* Redis-specific settings */}
                    {config.type === 'redis' && (
                        <>
                            <div className="grid gap-2">
                                <Label className="text-white">Redis Address</Label>
                                <Input
                                    value={config.redisAddress ?? ''}
                                    onChange={(e) => updateConfig({ redisAddress: e.target.value })}
                                    placeholder="localhost:6379"
                                    className="bg-brand-main-700/50 border-brand-main-500 text-white"
                                />
                            </div>

                            <div className="grid grid-cols-2 gap-4">
                                <div className="grid gap-2">
                                    <Label className="text-white">Database</Label>
                                    <Input
                                        type="number"
                                        min={0}
                                        max={15}
                                        value={config.redisDb ?? 0}
                                        onChange={(e) => updateConfig({ redisDb: parseInt(e.target.value) || 0 })}
                                        className="bg-brand-main-700/50 border-brand-main-500 text-white"
                                    />
                                </div>
                                <div className="grid gap-2">
                                    <Label className="text-white">Pool Size</Label>
                                    <Input
                                        type="number"
                                        min={1}
                                        value={config.redisPoolSize ?? 100}
                                        onChange={(e) => updateConfig({ redisPoolSize: parseInt(e.target.value) || 100 })}
                                        className="bg-brand-main-700/50 border-brand-main-500 text-white"
                                    />
                                </div>
                            </div>
                        </>
                    )}
                </>
            )}
        </div>
    )
}
