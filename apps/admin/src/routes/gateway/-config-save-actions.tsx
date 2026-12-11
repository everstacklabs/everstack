import { Button, toast } from '@everstack/ui/components'
import { Check, RotateCcw } from 'lucide-react'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import {
    useGatewayConfigStore,
    useSectionStates,
    useIsSaving,
    useIsResetting,
    useHasAnyChanges,
} from '@/stores/gateway-config-store'
import { CONFIG_SECTION_LABELS, type ConfigSectionName } from '@/server/gateway-config'

// The Config page's Save and Reset, at the end of its own toolbar row (they
// used to sit in the topbar). Both stay quiet until a section changes.

// Maps UI section names to their backend API section names.
const SECTION_API_MAP: Partial<Record<ConfigSectionName, ConfigSectionName>> = {
    agents: 'features',
    functions: 'features',
    mcp_gateway: 'features',
    sandbox: 'features',
    fastpath: 'features',
}
import {
    useUpdateRuntimeConfigSection,
    useResetRuntimeConfigSection,
} from '@/hooks/gateway/use-runtime-config'

export function GatewayConfigSaveActions() {
    const sectionStates = useSectionStates()
    const isSaving = useIsSaving()
    const isResetting = useIsResetting()
    const hasAnyChanges = useHasAnyChanges()

    const updateMutation = useUpdateRuntimeConfigSection()
    const resetMutation = useResetRuntimeConfigSection()

    const setIsSaving = useGatewayConfigStore((state) => state.setIsSaving)
    const setIsResetting = useGatewayConfigStore((state) => state.setIsResetting)
    const setSectionHasChanges = useGatewayConfigStore((state) => state.setSectionHasChanges)

    // Get sections that have changes
    const sectionsWithChanges = (Object.keys(sectionStates) as ConfigSectionName[]).filter(
        (section) => sectionStates[section].hasChanges
    )

    const handleSaveAll = async () => {
        if (sectionsWithChanges.length === 0) return

        setIsSaving(true)
        const errors: string[] = []
        const saved: string[] = []

        try {
            // Save all sections with changes
            for (const section of sectionsWithChanges) {
                const state = sectionStates[section]
                if (!state.config) continue

                try {
                    const apiSection = SECTION_API_MAP[section] ?? section
                    await updateMutation.mutateAsync({
                        section: apiSection,
                        config: state.config,
                    })
                    setSectionHasChanges(section, false)
                    saved.push(CONFIG_SECTION_LABELS[section])
                } catch (error) {
                    errors.push(CONFIG_SECTION_LABELS[section])
                }
            }

            if (saved.length > 0 && errors.length === 0) {
                toast.success(`All changes saved successfully`)
            } else if (saved.length > 0 && errors.length > 0) {
                toast.warning(`Saved ${saved.join(', ')} but failed to save ${errors.join(', ')}`)
            } else if (errors.length > 0) {
                toast.error(`Failed to save: ${errors.join(', ')}`)
            }
        } finally {
            setIsSaving(false)
        }
    }

    const handleResetAll = async () => {
        if (sectionsWithChanges.length === 0) return

        setIsResetting(true)
        const errors: string[] = []
        const reset: string[] = []

        try {
            // Reset all sections with changes
            for (const section of sectionsWithChanges) {
                try {
                    const apiSection = SECTION_API_MAP[section] ?? section
                    await resetMutation.mutateAsync(apiSection)
                    setSectionHasChanges(section, false)
                    reset.push(CONFIG_SECTION_LABELS[section])
                } catch (error) {
                    errors.push(CONFIG_SECTION_LABELS[section])
                }
            }

            if (reset.length > 0 && errors.length === 0) {
                toast.success(`All sections reset to defaults`)
            } else if (reset.length > 0 && errors.length > 0) {
                toast.warning(`Reset ${reset.join(', ')} but failed to reset ${errors.join(', ')}`)
            } else if (errors.length > 0) {
                toast.error(`Failed to reset: ${errors.join(', ')}`)
            }
        } finally {
            setIsResetting(false)
        }
    }

    // Quiet until something changes: the count, Reset and Save then come alive.
    return (
        <div className="flex items-center gap-1">
            {hasAnyChanges && (
                <span className="px-1 text-xs whitespace-nowrap text-warning max-md:hidden">
                    {sectionsWithChanges.length} modified
                </span>
            )}
            <Button
                variant="transparent"
                size="xs"
                className="h-7 gap-1.5 px-2 text-[13px] font-normal text-brand-main-300 hover:text-brand-main-50 [&_svg]:size-3.5"
                onClick={handleResetAll}
                disabled={!hasAnyChanges || isResetting || isSaving}
                title="Reset the modified sections to their defaults"
            >
                <RotateCcw aria-hidden />
                <span className="max-md:sr-only">{isResetting ? 'Resetting...' : 'Reset'}</span>
            </Button>
            <PrimaryAction
                label={isSaving ? 'Saving...' : 'Save config'}
                icon={<Check aria-hidden />}
                className="h-7"
                onClick={handleSaveAll}
                disabled={!hasAnyChanges || isSaving || isResetting}
            />
        </div>
    )
}
