import { replayMask } from '@/lib/replay-privacy'
import { createFileRoute } from '@tanstack/react-router'
import { useState, useEffect } from 'react'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelRows } from '@everstack/ui/rows'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { getConfigYAML, saveConfigYAML } from '@/server/providers'
import { useQueryClient } from '@tanstack/react-query'
import { providerKeys } from '@/hooks/vault/use-providers'

export const Route = createFileRoute('/vault/config/')({
    component: ConfigTab,
})

function ConfigTab() {
    const [yamlContent, setYamlContent] = useState('')
    const [hasChanges, setHasChanges] = useState(false)
    const [isSaving, setIsSaving] = useState(false)
    const [originalContent, setOriginalContent] = useState('')
    const queryClient = useQueryClient()

    const loadConfig = async () => {
        try {
            setIsLoading(true)
            const response = await getConfigYAML()
            const content = response.yamlContent
            setYamlContent(content)
            setOriginalContent(content)
            setHasChanges(false)
        } catch (error) {
            toast.error(`Failed to load config: ${error instanceof Error ? error.message : 'Unknown error'}`)
        } finally {
            setIsLoading(false)
        }
    }

    const saveConfig = async () => {
        try {
            setIsSaving(true)
            await saveConfigYAML(yamlContent)
            setOriginalContent(yamlContent)
            setHasChanges(false)

            // Invalidate provider queries to refresh data
            queryClient.invalidateQueries({ queryKey: providerKeys.all })

            toast.success('Config saved to YAML and database')
        } catch (error) {
            toast.error(`Failed to save config: ${error instanceof Error ? error.message : 'Unknown error'}`)
        } finally {
            setIsSaving(false)
        }
    }

    const handleContentChange = (newContent: string) => {
        setYamlContent(newContent)
        setHasChanges(newContent !== originalContent)
    }

    const handleReset = () => {
        setYamlContent(originalContent)
        setHasChanges(false)
    }

    useEffect(() => {
        loadConfig()
    }, [])

    return (
        <div className='flex h-full w-full flex-col overflow-hidden'>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    <span className="font-mono text-[13px] text-brand-main-100">gateway.yaml</span>
                    {hasChanges && (
                        <span className="rounded bg-warning-surface px-1.5 py-0.5 text-[11px] text-warning">Modified</span>
                    )}
                    {hasChanges && (
                        <Button variant="transparent" size="sm" className="h-7 text-[13px] text-brand-main-300" onClick={handleReset} disabled={isSaving}>
                            Reset
                        </Button>
                    )}
                    <PrimaryAction compact
                        label="Save config"
                        className="h-7"
                        icon={<Iconify.Icon icon="mdi:content-save" aria-hidden />}
                        onClick={saveConfig}
                        disabled={!hasChanges || isSaving}
                    >
                        {isSaving ? 'Saving...' : 'Save config'}
                    </PrimaryAction>
                </div>
            </PageTabsTrailing>

            <p className='shrink-0 px-4 py-2 text-xs text-brand-main-300 es-rule-b'>
                Saving writes this YAML to the gateway config file and the database. Check the syntax before you save.
            </p>

            {isLoading ? (
                <SkelRows count={8} label='Loading config' lead='none' lines={1} flush />
            ) : (
                <textarea
                    aria-label='Gateway configuration'
                    value={yamlContent}
                    onChange={(e) => handleContentChange(e.target.value)}
                    className='min-h-0 w-full flex-1 resize-none bg-transparent p-4 font-mono text-sm text-brand-main-100 placeholder:text-brand-main-400 focus:outline-none'
                    spellCheck={false}
                />
            )}
        </div>
    )
}
