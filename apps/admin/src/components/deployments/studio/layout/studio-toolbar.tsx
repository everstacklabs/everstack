import { Icon } from '@iconify/react'
import { Button, Input, toast } from '@everstack/ui/components'
import { Check, ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { ArrowLeft } from 'lucide-react'

import { StateWord } from '@/components/deployments/sandbox/status-line'
import {
    QUIET_BUTTON,
    QUIET_ICON_BUTTON,
    QuietIconButton,
    ToolbarDivider,
} from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'
import { useStudioStore } from '@/stores/studio-store'
import { useExecutionStore } from '@/stores/execution-store'
import { usePublishWorkflow, useUnpublishWorkflow } from '@/hooks/deployments/use-workflows'
import { useAutosave } from '@/hooks/deployments/use-autosave'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { useState } from 'react'
import { VersionHistorySheet } from './version-history-sheet'
import { VariablesSheet } from './variables-sheet'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, Tooltip, TooltipProvider } = ui

export function StudioToolbar() {
    const name = useStudioStore((s) => s.name)
    const setName = useStudioStore((s) => s.setName)
    const enabled = useStudioStore((s) => s.enabled)
    const workflowId = useStudioStore((s) => s.workflowId)
    const publishedSnapshot = useStudioStore((s) => s.publishedSnapshot)
    const version = useStudioStore((s) => s.version)
    const cancelDraftChanges = useStudioStore((s) => s.cancelDraftChanges)
    const past = useStudioStore((s) => s.past)
    const future = useStudioStore((s) => s.future)
    const undo = useStudioStore((s) => s.undo)
    const redo = useStudioStore((s) => s.redo)
    const [isCopied, setIsCopied] = useState(false)
    const [isVersionHistoryOpen, setIsVersionHistoryOpen] = useState(false)
    const isVariablesPanelOpen = useStudioStore((s) => s.isVariablesPanelOpen)
    const setVariablesPanelOpen = useStudioStore((s) => s.setVariablesPanelOpen)

    const publishWorkflow = usePublishWorkflow()
    const unpublishWorkflow = useUnpublishWorkflow()
    const { status: autosaveStatus, flush } = useAutosave()

    const handlePublish = async () => {
        if (!workflowId) return
        try {
            // Flush any pending draft saves before publishing
            flush()
            const res = await publishWorkflow.mutateAsync(workflowId)
            if (res.workflow) {
                const state = useStudioStore.getState()
                useStudioStore.getState().setWorkflowData({
                    id: res.workflow.id,
                    name: res.workflow.name || state.name,
                    description: res.workflow.description || state.description,
                    nodes: state.nodes,
                    edges: state.edges,
                    viewport: state.viewport,
                    enabled: res.workflow.enabled ?? true,
                    version: res.workflow.version ?? state.version,
                })
                // setWorkflowData already clears publishedSnapshot
            }
        } catch (error) {
            console.error('Failed to publish workflow:', error)
        }
    }

    const handleMoveToDraft = async () => {
        if (!workflowId) return
        try {
            const res = await unpublishWorkflow.mutateAsync(workflowId)
            if (res.workflow) {
                const state = useStudioStore.getState()
                useStudioStore.getState().setWorkflowData({
                    id: res.workflow.id,
                    name: res.workflow.name || state.name,
                    description: res.workflow.description || state.description,
                    nodes: state.nodes,
                    edges: state.edges,
                    viewport: state.viewport,
                    enabled: res.workflow.enabled ?? false,
                    version: res.workflow.version ?? state.version,
                })
            }
        } catch (error) {
            console.error('Failed to move workflow to draft:', error)
        }
    }

    const handleCopy = async (text: string) => {
        await copyToClipboard(text)
        toast.success('Workflow link copied')
        setIsCopied(true)
        setTimeout(() => setIsCopied(false), 2000)
    }

    const busy = publishWorkflow.isPending || unpublishWorkflow.isPending
    const published = enabled || publishedSnapshot !== null

}
