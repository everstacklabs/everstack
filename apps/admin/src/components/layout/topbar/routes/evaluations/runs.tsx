import { useState } from 'react'
import { useDatasets } from '@/hooks/evaluations/use-datasets'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useCreateEvalRun } from '@/hooks/evaluations/use-evals'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { CompareRunsButton } from '@/components/evaluations/eval-run-select-sheet'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Sheet,
    SheetContent,
    SheetHeader,
    SheetTitle,
    SheetDescription,
    SheetBody,
    Textarea,
} = ui

function NewEvalRunButton() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    const { data: datasets } = useDatasets()
    const { data: scoreConfigs } = useScoreConfigs()
    const { data: gatewayModels } = useGatewayModels()
    const createMutation = useCreateEvalRun()

    const [dialogOpen, setDialogOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [datasetId, setDatasetId] = useState('')
    const [targetType, setTargetType] = useState('model')
    const [modelId, setModelId] = useState('')
    const [selectedScorers, setSelectedScorers] = useState<string[]>([])

    if (gate.isBlocked) return null

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name,
                datasetId,
                description: description || undefined,
                evalTargetType: targetType,
                evalTargetId: targetType === 'model' ? modelId || undefined : undefined,
                scorerConfigIds: selectedScorers,
            })
            setDialogOpen(false)
            setName('')
            setDescription('')
            setDatasetId('')
            setTargetType('model')
            setModelId('')
            setSelectedScorers([])
            toast.success('Evaluation run started successfully')
        } catch {
            toast.error('Failed to start evaluation run')
        }
    }

    const toggleScorer = (id: string) => {
        setSelectedScorers(prev =>
            prev.includes(id) ? prev.filter(s => s !== id) : [...prev, id]
        )
    }

}

export const EvaluationsRunsActions: ActionGroup[] = [
    {
        title: 'Eval Runs',
        actions: [
            {
                type: 'custom',
                key: 'compare-runs',
                label: 'Compare',
                component: CompareRunsButton,
            },
            {
                type: 'custom',
                key: 'new-eval-run',
                requiredPermission: 'resource:create',
                label: 'New Eval Run',
                component: NewEvalRunButton,
            },
        ],
    },
]
