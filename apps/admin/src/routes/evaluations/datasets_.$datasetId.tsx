import { useState } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useDataset, useDatasetItems, useCreateDatasetItem, useDeleteDatasetItem } from '@/hooks/evaluations/use-datasets'
import { ui } from '@everstack/ui'


export const Route = createFileRoute('/evaluations/datasets_/$datasetId')({
    component: DatasetDetailPage,
})

function DatasetDetailPage() {
    const { datasetId } = Route.useParams()
    const navigate = useNavigate()
    const { data: dataset, isLoading: datasetLoading } = useDataset(datasetId)
    const { data: items, isLoading: itemsLoading } = useDatasetItems(datasetId)
    const createItemMutation = useCreateDatasetItem()
    const deleteItemMutation = useDeleteDatasetItem()

    const [addDialogOpen, setAddDialogOpen] = useState(false)
    const [inputJson, setInputJson] = useState('{}')
    const [expectedOutputJson, setExpectedOutputJson] = useState('{}')

    const handleAddItem = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            const input = JSON.parse(inputJson)
            const expectedOutput = expectedOutputJson.trim() ? JSON.parse(expectedOutputJson) : undefined
            await createItemMutation.mutateAsync({
                datasetId,
                input,
                expectedOutput,
            })
            setAddDialogOpen(false)
            setInputJson('{}')
            setExpectedOutputJson('{}')
        } catch (err) {
            if (err instanceof SyntaxError) {
                alert('Invalid JSON in input or expected output')
            }
        }
    }

    const handleDeleteItem = async (e: React.MouseEvent, itemId: string) => {
        e.stopPropagation()
        if (!confirm('Delete this dataset item?')) return
        await deleteItemMutation.mutateAsync({ id: itemId, datasetId })
    }

    if (datasetLoading) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Loading dataset...</div>
            </div>
        )
    }

    if (!dataset) {
        return (
            <div className="p-6">
                <div className="text-zinc-400">Dataset not found.</div>
            </div>
        )
    }

}
