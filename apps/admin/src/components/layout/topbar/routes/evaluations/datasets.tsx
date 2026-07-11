import { useState } from 'react'
import { useCreateDataset } from '@/hooks/evaluations/use-datasets'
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
    Textarea,
} = ui

function NewDatasetButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const createMutation = useCreateDataset()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')

    if (gate.isBlocked) return null

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                description: description || undefined,
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            toast.success('Dataset created successfully')
        } catch {
            toast.error('Failed to create dataset')
        }
    }

    return (
        <>
            <Button variant="default" onClick={() => setDialogOpen(true)}>
                <div className="flex items-center gap-2">
                    New Dataset
                </div>
            </Button>

            <Sheet open={dialogOpen} onOpenChange={setDialogOpen}>
                <SheetContent side="right" className="min-w-[480px]">
                    <SheetHeader>
                        <SheetTitle>Create Dataset</SheetTitle>

                    </SheetHeader>

                    {createMutation.error && (
                        <div className="rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-sm text-red-400 light:text-red-600">
                            {(createMutation.error as Error).message}
                        </div>
                    )}

                    <form onSubmit={handleCreate} className="space-y-4 p-4">
                        <div className="space-y-2">
                            <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                            <Input
                                placeholder="My Evaluation Dataset"
                                value={name}
                                onChange={(e) => setName(e.target.value)}
                                required
                                className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                            />
                        </div>
                        <div className="space-y-2">
                            <Label className="text-white light:text-brand-main-50 font-medium">Description</Label>
                            <Textarea
                                placeholder="Describe what this dataset evaluates..."
                                value={description}
                                onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setDescription(e.target.value)}
                                rows={3}
                                className="bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm"
                            />
                        </div>
                        <div className="flex justify-end gap-3 mt-6 border-t border-brand-main-700/60 pt-4">
                            <Button type="button" variant="outline" onClick={() => setDialogOpen(false)}>
                                Cancel
                            </Button>
                            <Button type="submit" disabled={createMutation.isPending}>
                                {createMutation.isPending ? 'Creating...' : 'Create Dataset'}
                            </Button>
                        </div>
                    </form>
                </SheetContent>
            </Sheet>
        </>
    )
}

export const EvaluationsDatasetsActions: ActionGroup[] = [
    {
        title: 'Datasets',
        actions: [
            {
                type: 'custom',
                key: 'new-dataset',
                label: 'New Dataset',
                component: NewDatasetButton,
            },
        ],
    },
]
