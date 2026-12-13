import { ui } from '@everstack/ui'
import { useNewModels } from '@/hooks/vault/use-catalog'

const { Badge } = ui

interface NewModelsIndicatorProps {
    providerName?: string
}

export function NewModelsIndicator({ providerName }: NewModelsIndicatorProps) {
    const { data: newModels } = useNewModels(providerName)

    // Check if this provider has new models
    const hasNewModels = newModels && newModels.models && newModels.models.some(
        model => !providerName || model.provider === providerName
    )

    if (!hasNewModels) {
        return null
    }

    return (
        <Badge
            size="sm"
            variant="default"
            className="bg-[var(--es-press)] border-[var(--es-edge-strong)] text-xs hover:bg-success-solid text-brand-main-50 hover:text-success-solid-foreground"
        >
            NEW
        </Badge>
    )
}

