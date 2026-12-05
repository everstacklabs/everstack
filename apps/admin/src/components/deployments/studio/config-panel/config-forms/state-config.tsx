import { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import type { StateConfig } from '../../types'

interface Props { config: StateConfig; onChange: (config: StateConfig) => void }

const FIELD_CLASS = 'bg-brand-main-700/50 border-brand-main-500 text-white light:text-brand-main-50'

const OPERATION_HELP: Record<StateConfig['operation'], string> = {
    get: 'Reads the saved value. Takes the Out path.',
    set: 'Saves the value. Takes the Out path.',
    detect_change: 'Compares the value with the last saved one and takes the Changed or Unchanged path. The first run saves a baseline and takes the Unchanged path.',
}

export function StateConfigForm({ config, onChange }: Props) {
    const operation = config.operation ?? 'get'
    const usesValue = operation === 'set' || operation === 'detect_change'

    return (
        <div className="space-y-4">
            <p className="text-xs text-brand-main-400">Saved between runs for this workflow.</p>
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Operation</Label>
                <Select
                    value={operation}
                    onValueChange={(v) => onChange({ ...config, operation: v as StateConfig['operation'] })}
                >
                    <SelectTrigger className={FIELD_CLASS}>
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="get">Get</SelectItem>
                        <SelectItem value="set">Set</SelectItem>
                        <SelectItem value="detect_change">Detect change</SelectItem>
                    </SelectContent>
                </Select>
                <p className="text-xs text-brand-main-400">{OPERATION_HELP[operation]}</p>
            </div>
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Key</Label>
                <Input
                    value={config.key ?? ''}
                    onChange={(e) => onChange({ ...config, key: e.target.value })}
                    className={FIELD_CLASS}
                    placeholder="pricing_page"
                />
            </div>
            {usesValue && (
                <div className="space-y-1.5">
                    <Label className="text-sm text-brand-main-200">Value</Label>
                    <textarea
                        value={config.value ?? ''}
                        onChange={(e) => onChange({ ...config, value: e.target.value })}
                        className="w-full rounded-md bg-brand-main-700/50 border border-brand-main-500 text-white light:text-brand-main-50 text-sm px-3 py-2 min-h-[80px] resize-y placeholder:text-brand-main-400 focus:outline-none focus:ring-2 focus:ring-brand-secondary-500"
                        placeholder="{{$prev.body}}"
                    />
                </div>
            )}
            {usesValue && (
                <div className="space-y-1.5">
                    <Label className="text-sm text-brand-main-200">{operation === 'detect_change' ? 'Compare as' : 'Save as'}</Label>
                    <Select
                        value={config.normalize ?? 'text'}
                        onValueChange={(v) => onChange({ ...config, normalize: v as StateConfig['normalize'] })}
                    >
                        <SelectTrigger className={FIELD_CLASS}>
                            <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                            <SelectItem value="text">Text</SelectItem>
                            <SelectItem value="raw">Raw</SelectItem>
                        </SelectContent>
                    </Select>
                    <p className="text-xs text-brand-main-400">
                        Text strips HTML tags, scripts and extra whitespace. Raw keeps the value as is.
                    </p>
                </div>
            )}
        </div>
    )
}
