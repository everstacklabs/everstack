import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@everstack/utils/functions/cn'
import type { ProviderAPIKey } from '@everstack/proto/everstack/providers/providers_pb'

const { Input, Label, Button } = ui

interface APIKeyRowProps {
    apiKey: ProviderAPIKey
    onUpdateWeight: (keyId: string, weight: number) => void
    onToggle: (keyId: string, isActive: boolean) => void
    onDelete: (keyId: string) => void
}

export function APIKeyRow({ apiKey, onUpdateWeight, onToggle, onDelete }: APIKeyRowProps) {
    const [weight, setWeight] = useState(apiKey.weight)
    const [isEditing, setIsEditing] = useState(false)

    const handleWeightSave = () => {
        if (weight !== apiKey.weight && weight > 0) {
            onUpdateWeight(apiKey.id, weight)
        }
        setIsEditing(false)
    }

    const handleWeightChange = (value: string) => {
        const num = parseInt(value)
        if (!isNaN(num) && num > 0) {
            setWeight(num)
        }
    }

    return (
        <div className={cn(
            "flex items-center gap-3 p-3 border rounded-md transition-all",
            apiKey.isActive
                ? "bg-brand-main-700 border-brand-main-500"
                : "bg-brand-main-800/50 border-brand-main-600/50 opacity-60"
        )}>
            {/* Key Info */}
            <div className="flex-1 min-w-0">
                <div className="flex items-center gap-2">
                    <div className="text-sm font-medium text-white truncate">
                        {apiKey.keyName}
                    </div>
                    {!apiKey.isActive && (
                        <span className="text-xs px-1.5 py-0.5 rounded bg-yellow-600/20 text-yellow-400 border border-yellow-600/30">
                            Inactive
                        </span>
                    )}
                </div>
                <div className="text-xs text-white/50 font-mono">
                    {apiKey.keyMasked}
                </div>
            </div>

            {/* Weight Control */}
            <div className="flex items-center gap-2">
                <Label className="text-xs text-white/60 whitespace-nowrap">Weight:</Label>
                {isEditing ? (
                    <div className="flex items-center gap-1">
                        <Input
                            type="number"
                            min="1"
                            value={weight}
                            onChange={(e) => handleWeightChange(e.target.value)}
                            className="w-16 h-7 text-sm bg-brand-main-600 border-brand-main-400 text-white"
                            autoFocus
                        />
                        <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            onClick={handleWeightSave}
                            className="h-7 w-7 p-0"
                        >
                            <Iconify.Icon icon="heroicons:check" className="size-4 text-green-400" />
                        </Button>
                    </div>
                ) : (
                    <button
                        type="button"
                        onClick={() => setIsEditing(true)}
                        className="text-sm text-white bg-brand-main-600 hover:bg-brand-main-500 px-2 py-0.5 rounded transition-colors"
                    >
                        {weight}
                    </button>
                )}
            </div>

            {/* Actions */}
            <div className="flex items-center gap-1">
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => onToggle(apiKey.id, !apiKey.isActive)}
                    className="h-7 w-7 p-0"
                    title={apiKey.isActive ? "Deactivate" : "Activate"}
                >
                    <Iconify.Icon
                        icon={apiKey.isActive ? "heroicons:eye" : "heroicons:eye-slash"}
                        className={cn("size-4", apiKey.isActive ? "text-blue-400" : "text-gray-400")}
                    />
                </Button>
                <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => onDelete(apiKey.id)}
                    className="h-7 w-7 p-0"
                    title="Delete"
                >
                    <Iconify.Icon icon="heroicons:trash" className="size-4 text-red-400" />
                </Button>
            </div>
        </div>
    )
}

