import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { useCatalogStatus } from '@/hooks/vault/use-catalog'
import { ChangelogModal } from './changelog-dialog'

const { Button } = ui

export function CatalogUpdateBanner() {
    const { data: status } = useCatalogStatus()
    const [showChangelog, setShowChangelog] = useState(false)

    if (!status || !status.hasUpdates) {
        return null
    }

    const totalNewItems = (status.newModelsCount || 0) + (status.newProvidersCount || 0)
    const summaryParts = [
        status.newProvidersCount > 0
            ? `${status.newProvidersCount} provider${status.newProvidersCount === 1 ? '' : 's'} added`
            : '',
        status.newModelsCount > 0
            ? `${status.newModelsCount} model${status.newModelsCount === 1 ? '' : 's'} added`
            : '',
    ].filter(Boolean)

    return (
        <>
            <div className="flex items-center justify-between gap-3 border border-brand-main-600 bg-brand-main-800/50 px-3 py-2">
                <div className="flex min-w-0 items-center gap-2.5">
                    <span className="flex size-6 shrink-0 items-center justify-center rounded-sm bg-brand-secondary-500/10 text-brand-secondary-300">
                        <Iconify.Icon icon="material-symbols:update" className="size-4" />
                    </span>
                    <div className="min-w-0">
                        <div className="flex items-center gap-2">
                            <span className="text-xs font-medium text-white light:text-brand-main-50">
                                Provider catalog updated
                            </span>
                            <span className="text-xs text-white/45 light:text-black/45">
                                {totalNewItems} change{totalNewItems === 1 ? '' : 's'}
                            </span>
                        </div>
                        {summaryParts.length > 0 && (
                            <p className="mt-0.5 truncate text-xs text-white/55 light:text-black/55">
                                {summaryParts.join(', ')}
                            </p>
                        )}
                    </div>
                </div>
                <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setShowChangelog(true)}
                    className="h-7 shrink-0 rounded-xs px-2 text-xs text-white/75 light:text-black/75 hover:bg-brand-main-700 hover:text-white light:hover:text-brand-main-50"
                >
                    <Iconify.Icon icon="material-symbols:history" className="size-4" />
                    Changelog
                </Button>
            </div>

            <ChangelogModal
                open={showChangelog}
                onOpenChange={setShowChangelog}
            />
        </>
    )
}
