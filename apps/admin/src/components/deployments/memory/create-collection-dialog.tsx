import { useState } from 'react'
import {
    Dialog,
    DialogContent,
    DialogHeader,
    DialogTitle,
    DialogFooter,
    Button,
    Input,
    Label,
    Textarea,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    toast,
} from '@everstack/ui/components'
import { useCreateCollection } from '@/hooks/deployments/use-memory'

interface Props {
    open: boolean
    onOpenChange: (open: boolean) => void
}

export function CreateCollectionDialog({ open, onOpenChange }: Props) {
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [distanceMetric, setDistanceMetric] = useState('cosine')
    const [embeddingModel, setEmbeddingModel] = useState('')
    const [embeddingDimension, setEmbeddingDimension] = useState<number>(0)

    const createMutation = useCreateCollection()

    const handleSubmit = () => {
        if (!name.trim()) {
            toast.error('Collection name is required')
            return
        }

        createMutation.mutate(
            {
                name: name.trim(),
                description: description.trim() || undefined,
                distanceMetric,
                embeddingModel: embeddingModel.trim() || undefined,
                embeddingDimension: embeddingDimension > 0 ? embeddingDimension : undefined,
            },
            {
                onSuccess: () => {
                    toast.success(`Collection "${name}" created`)
                    onOpenChange(false)
                    setName('')
                    setDescription('')
                    setDistanceMetric('cosine')
                    setEmbeddingModel('')
                    setEmbeddingDimension(0)
                },
                onError: (err) => toast.error(`Failed to create collection: ${err.message}`),
            }
        )
    }

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="bg-brand-main-800 border-brand-main-600 text-white max-w-md">
                <DialogHeader>
                    <DialogTitle>Create Memory Collection</DialogTitle>
                </DialogHeader>

                <div className="space-y-4 py-2">
                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Name *</Label>
                        <Input
                            value={name}
                            onChange={(e) => setName(e.target.value)}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            placeholder="e.g. knowledge-base"
                        />
                    </div>

                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Description</Label>
                        <Textarea
                            value={description}
                            onChange={(e) => setDescription(e.target.value)}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            placeholder="Optional description..."
                            rows={2}
                        />
                    </div>

                    <div className="space-y-1.5 w-full">
                        <Label className="text-sm text-brand-main-200">Distance Metric</Label>
                        <Select value={distanceMetric} onValueChange={setDistanceMetric}>
                            <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white w-full">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="cosine">Cosine</SelectItem>
                                <SelectItem value="euclidean">Euclidean</SelectItem>
                                <SelectItem value="dot_product">Dot Product</SelectItem>
                            </SelectContent>
                        </Select>
                    </div>

                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Embedding Model</Label>
                        <Input
                            value={embeddingModel}
                            onChange={(e) => setEmbeddingModel(e.target.value)}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            placeholder="Leave blank for system default"
                        />
                    </div>

                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Embedding Dimension</Label>
                        <Input
                            type="number"
                            value={embeddingDimension || ''}
                            onChange={(e) => setEmbeddingDimension(Number(e.target.value))}
                            className="bg-brand-main-700/50 border-brand-main-500 text-white"
                            placeholder="0 = system default"
                        />
                    </div>
                </div>

                <DialogFooter>
                    <Button variant="ghost" onClick={() => onOpenChange(false)}>
                        Cancel
                    </Button>
                    <Button
                        variant="default"
                        onClick={handleSubmit}
                        disabled={createMutation.isPending}
                    >
                        {createMutation.isPending ? 'Creating...' : 'Create'}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    )
}
