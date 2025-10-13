import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useCatalogStatus } from '@/hooks/vault/use-catalog'
import { ChangelogModal } from './changelog-dialog'

const { Button, Card, CardContent } = ui

export function CatalogUpdateBanner() {
    const { data: status } = useCatalogStatus()
    const [showChangelog, setShowChangelog] = useState(false)

    if (!status || !status.hasUpdates) {
        return null
    }

    const totalNewItems = (status.newModelsCount || 0) + (status.newProvidersCount || 0)

    return (
        <>
            <Card className="bg-brand-secondary-50 dark:bg-blue-950/20 border-blue-200 rounded-sm dark:border-brand-secondary-800 py-1">
                <CardContent className="flex items-center justify-between pl-2 pr-1">
                    <div className="flex items-center gap-3">
                        <Iconify.Icon icon="material-symbols:update" className="size-4 text-brand-secondary-600" />
                        <div className="flex-1 mb-0.5">
                            <span className="font-medium text-brand-secondary-800 text-xs dark:text-brand-secondary-200">
                                {totalNewItems} new {totalNewItems === 1 ? 'item' : 'items'} available!
                            </span>
                            <span className="text-xs text-brand-secondary-700 dark:text-brand-secondary-300 ml-2">
                                {status.newModelsCount > 0 && `${status.newModelsCount} new models`}
                                {status.newModelsCount > 0 && status.newProvidersCount > 0 && ', '}
                                {status.newProvidersCount > 0 && `${status.newProvidersCount} new providers`}
                            </span>
                        </div>
                    </div>
                    <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setShowChangelog(true)}
                        className="ml-4 text-xs px-2 rounded-xs"
                    >
                        <Iconify.Icon icon="material-symbols:history" className="size-4" />
                        View Changes
                    </Button>
                </CardContent>
            </Card>

            <ChangelogModal
                open={showChangelog}
                onOpenChange={setShowChangelog}
            />
        </>
    )
}
