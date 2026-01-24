import { Switch, Label } from '@everstack/ui/components'
import { type FeaturesConfig, FEATURES_FIELD_METADATA } from './types'

interface FeaturesFormProps {
    config: FeaturesConfig
    onChange: (config: FeaturesConfig) => void
}

// Feature keys derived from the type - ensures type safety with proto
const FEATURE_KEYS = Object.keys(FEATURES_FIELD_METADATA) as Array<keyof typeof FEATURES_FIELD_METADATA>

export function FeaturesForm({ config, onChange }: FeaturesFormProps) {
    const updateConfig = (key: string, value: boolean) => {
        onChange({ ...config, [key]: value })
    }

    return (
        <div className="space-y-4">
            {FEATURE_KEYS.map((key) => {
                const metadata = FEATURES_FIELD_METADATA[key]
                const value = config[key as keyof FeaturesConfig] ?? false

                return (
                    <div key={key} className="flex items-center justify-between py-2 border-b border-brand-main-600/50 last:border-0">
                        <div>
                            <Label className="text-white">{metadata.label}</Label>
                            <p className="text-sm text-brand-main-200 mt-0.5">
                                {metadata.description}
                            </p>
                        </div>
                        <Switch
                            checked={value as boolean}
                            onCheckedChange={(checked) => updateConfig(key, checked)}
                        />
                    </div>
                )
            })}
        </div>
    )
}
