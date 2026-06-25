import { useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { GitCompare, Plus } from 'lucide-react'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { useCreatePrompt } from '@/hooks/evaluations/use-prompts'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'

const {
    Input,
    Label,
    Sheet,
    SheetBody,
    SheetContent,
    SheetDescription,
    SheetHeader,
    SheetTitle,
    Textarea,
} = ui

function ComparePromptsButton() {
    const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)
    const navigate = useNavigate()
    if (gate.isBlocked) return null
    return (
        <Button
            variant="outline"
            onClick={() => void navigate({ to: '/evaluations/prompts-library/compare' })}
        >
            <GitCompare className="h-3.5 w-3.5 mr-1.5" />
            Compare
        </Button>
    )
}

function CreatePromptButton() {
    const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)
    const createMutation = useCreatePrompt()
    const [open, setOpen] = useState(false)
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [tags, setTags] = useState('')

    if (gate.isBlocked) return null

    const handleCreate = async (e: React.FormEvent) => {
        e.preventDefault()
        try {
            await createMutation.mutateAsync({
                name: name.trim(),
                description: description || undefined,
                tags: tags.split(',').map((t) => t.trim()).filter(Boolean),
            })
            setName('')
            setDescription('')
            setTags('')
            setOpen(false)
            toast.success('Prompt created successfully')
        } catch (err) {
            toast.error((err as Error)?.message ?? 'Failed to create prompt')
        }
    }

}

export const EvaluationsPromptsLibraryActions: ActionGroup[] = [
    {
        title: 'Prompts',
        actions: [
            {
                type: 'custom',
                key: 'compare-prompts',
                label: 'Compare',
                component: ComparePromptsButton,
            },
            {
                type: 'custom',
                key: 'create-prompt',
                label: 'Create Prompt',
                component: CreatePromptButton,
            },
        ],
    },
]
