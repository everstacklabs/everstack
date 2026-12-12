import { useState } from 'react'
import { ui } from '@everstack/ui'
import { OverflowMenu } from '@/components/layout/shell/toolbar-controls'
import type { ProviderAPIKey } from '@everstack/proto/everstack/providers/providers_pb'
import { replayMask } from '@/lib/replay-privacy'

const { Input, Button } = ui

interface APIKeyRowProps {
    apiKey: ProviderAPIKey
    disabled?: boolean
    onUpdateWeight: (keyId: string, weight: number) => void
    onToggle: (keyId: string, isActive: boolean) => void
    onDelete: (keyId: string) => void
}

export function APIKeyRow({ apiKey, disabled, onUpdateWeight, onToggle, onDelete }: APIKeyRowProps) {
    const [weight, setWeight] = useState<string | null>(null)
    const isConfigKey = apiKey.source === 'config'
    const valid = Number.isInteger(Number(weight)) && Number(weight) > 0 && Number(weight) <= 2147483647
    return (
        <div
            className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] pt-3 text-xs text-brand-main-200"
            {...replayMask}
        >
            <div className="min-w-0 flex-1 basis-32">
                <p className="truncate text-sm font-medium text-brand-main-50">{apiKey.keyName}</p>
                <p className="mt-1 truncate">
                    <span className="font-mono">{apiKey.keyMasked}</span> · {apiKey.isActive ? 'Enabled' : 'Disabled'}
                </p>
                {isConfigKey && <p className="mt-1 text-brand-main-300">Managed by gateway.yaml</p>}
            </div>
            {weight !== null && !isConfigKey ? (
                <div className="flex items-center gap-2">
                    <Input
                        aria-label="Key weight"
                        type="number"
                        min="1"
                        value={weight}
                        onChange={(e) => setWeight(e.target.value)}
                        className="h-7 w-16"
                        autoFocus
                    />
                    <Button size="sm" variant="outline" onClick={() => setWeight(null)}>
                        Cancel
                    </Button>
                    <Button
                        size="sm"
                        disabled={disabled || !valid}
                        onClick={() => {
                            if (valid && Number(weight) !== apiKey.weight) onUpdateWeight(apiKey.id, Number(weight))
                            setWeight(null)
                        }}
                    >
                        Save weight
                    </Button>
                </div>
            ) : (
                <>
                    <span className="tabular-nums">Weight {apiKey.weight}</span>
                    {!isConfigKey && (
                        <OverflowMenu
                            label="Key actions"
                            actions={[
                                {
                                    key: 'weight',
                                    label: 'Change weight',
                                    disabled,
                                    onSelect: () => setWeight(String(apiKey.weight)),
                                },
                                {
                                    key: 'toggle',
                                    label: apiKey.isActive ? 'Disable key' : 'Enable key',
                                    disabled,
                                    onSelect: () => onToggle(apiKey.id, !apiKey.isActive),
                                },
                                'separator',
                                { key: 'remove', label: 'Delete key', disabled, onSelect: () => onDelete(apiKey.id) },
                            ]}
                        />
                    )}
                </>
            )}
        </div>
    )
}
