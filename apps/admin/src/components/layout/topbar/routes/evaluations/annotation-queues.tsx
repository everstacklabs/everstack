import { useState } from 'react'
import { useCreateQueue } from '@/hooks/evaluations/use-annotations'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Input,
    Label,
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetBody,
    Textarea,
} = ui

function NewQueueButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const createMutation = useCreateQueue()
    const { data: scoreConfigs } = useScoreConfigs()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [selectedScoreConfigIds, setSelectedScoreConfigIds] = useState<string[]>([])

    if (gate.isBlocked) return null

    const toggleScoreConfig = (id: string) => {
        setSelectedScoreConfigIds(prev =>
            prev.includes(id) ? prev.filter(s => s !== id) : [...prev, id]
        )
    }

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                description: description || undefined,
                scoreConfigIds: selectedScoreConfigIds,
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            setSelectedScoreConfigIds([])
            toast.success('Annotation queue created')
        } catch {
            toast.error('Failed to create annotation queue')
        }
    }

    return (
        <>
            <Button variant="default" onClick={() => setDialogOpen(true)}>
                New Queue
            </Button>

            <Sheet open={dialogOpen} onOpenChange={setDialogOpen}>
                <SheetContent side="right" className="min-w-[480px]">
                    <SheetHeader>
                        <SheetTitle>Create Annotation Queue</SheetTitle>

                    </SheetHeader>

                    <SheetBody>
                        {createMutation.error && (
                            <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400 light:text-red-600">
                                {(createMutation.error as Error).message}
                            </div>
                        )}

                        <form onSubmit={handleCreate} className="space-y-4 py-4">
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                                <Input
                                    placeholder="e.g., Customer Support QA"
                                    value={name}
                                    onChange={(e) => setName(e.target.value)}
                                    required
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Description</Label>
                                <Textarea
                                    placeholder="Describe the annotation task..."
                                    value={description}
                                    onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setDescription(e.target.value)}
                                    rows={2}
                                    className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                                />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Score Configs</Label>
                                <div className="space-y-1 max-h-32 overflow-y-auto border border-brand-main-700/40 rounded-lg p-3 bg-brand-main-900/40">
                                    {!scoreConfigs || scoreConfigs.length === 0 ? (
                                        <p className="text-white/45 light:text-black/45 text-sm">No score configs. Create some in Score Configurations first.</p>
                                    ) : (
                                        scoreConfigs.map((sc: any) => (
                                            <label key={sc.id} className="flex items-center gap-2 text-sm text-zinc-300 light:text-zinc-700 cursor-pointer hover:text-white light:hover:text-brand-main-50 py-1">
                                                <input
                                                    type="checkbox"
                                                    checked={selectedScoreConfigIds.includes(sc.id)}
                                                    onChange={() => toggleScoreConfig(sc.id)}
                                                    className="rounded border-brand-main-700"
                                                />
                                                {sc.name}
                                                <span className="text-white/45 light:text-black/45 text-xs">({sc.dataType})</span>
                                            </label>
                                        ))
                                    )}
                                </div>
                            </div>
                            <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                                <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>
                                    Cancel
                                </Button>
                                <Button type="submit" disabled={createMutation.isPending}>
                                    {createMutation.isPending ? 'Creating...' : 'Create Queue'}
                                </Button>
                            </div>
                        </form>
                    </SheetBody>
                </SheetContent>
            </Sheet>
        </>
    )
}

export const EvaluationsAnnotationQueuesActions: ActionGroup[] = [
    {
        title: 'Annotation Queues',
        actions: [
            {
                type: 'custom',
                key: 'new-queue',
                label: 'New Queue',
                component: NewQueueButton,
            },
        ],
    },
]
