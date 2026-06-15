import { useState } from 'react'
import { Button } from '@everstack/ui/components'
import { BookOpen, Eraser, Loader2, Play, Save, Square } from 'lucide-react'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { usePlaygroundStore } from '@/stores/playground-store'
import {
    usePlaygroundRunStore,
    usePlaygroundMetadata,
    usePlaygroundCanRun,
    useAnyRunning,
} from '@/stores/playground-run-store'
import { LoadPromptDialog, SavePromptDialog } from '@/components/playground/prompt-dialogs'

/** Load-from-library / save-to-library controls for the composer. */
function PlaygroundPromptActions() {
    const [loadOpen, setLoadOpen] = useState(false)
    const [saveOpen, setSaveOpen] = useState(false)
    const firstVariant = usePlaygroundStore((s) => s.variants[0])

    return (
        <>
            <Button variant="outline" onClick={() => setLoadOpen(true)}>
                <BookOpen className="h-3.5 w-3.5 mr-1.5" />
                Load
            </Button>
            <Button variant="outline" onClick={() => setSaveOpen(true)}>
                <Save className="h-3.5 w-3.5 mr-1.5" />
                Save
            </Button>
            <LoadPromptDialog open={loadOpen} onOpenChange={setLoadOpen} />
            <SavePromptDialog
                open={saveOpen}
                onOpenChange={setSaveOpen}
                configVariant={firstVariant}
            />
        </>
    )
}

/** Run-all / stop-all / clear controls, shared with the page via the run store. */
function PlaygroundRunActions() {
    const runAll = usePlaygroundRunStore((s) => s.runAll)
    const stopAll = usePlaygroundRunStore((s) => s.stopAll)
    const clear = usePlaygroundRunStore((s) => s.clear)
    const variantCount = usePlaygroundStore((s) => s.variants.length)
    const anyRunning = useAnyRunning()
    const canRun = usePlaygroundCanRun()
    const metadata = usePlaygroundMetadata()

    return (
        <>
            <Button
                variant="outline"
                onClick={clear}
                disabled={anyRunning}
                title="Clear outputs"
            >
                <Eraser className="h-3.5 w-3.5" />
            </Button>
            {anyRunning ? (
                <Button variant="destructive" onClick={stopAll}>
                    <Square className="h-3.5 w-3.5 mr-1.5" /> Stop
                </Button>
            ) : (
                <Button variant="default" onClick={() => void runAll(metadata)} disabled={!canRun}>
                    {anyRunning ? (
                        <Loader2 className="h-3.5 w-3.5 mr-1.5 animate-spin" />
                    ) : (
                        <Play className="h-3.5 w-3.5 mr-1.5" />
                    )}
                    Run {variantCount > 1 ? 'all' : ''}
                </Button>
            )}
        </>
    )
}

export const EvaluationsPlaygroundActions: ActionGroup[] = [
    {
        title: 'Playground',
        actions: [
            {
                type: 'custom',
                key: 'playground-prompts',
                label: 'Prompt library',
                component: PlaygroundPromptActions,
            },
            {
                type: 'custom',
                key: 'playground-run',
                label: 'Run',
                component: PlaygroundRunActions,
            },
        ],
    },
]
