import { Button, Input, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { ArrowLeft, Braces, Check, CircleAlert, History, Loader2, Play, Redo2, Settings, Undo2 } from 'lucide-react'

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
import { publicationState } from '../utils/publication'
import type { useAutosave } from '@/hooks/deployments/use-autosave'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { useState } from 'react'
import { VersionHistorySheet } from './version-history-sheet'
import { VariablesSheet } from './variables-sheet'
import { inspectGraph } from '../testing/diagnostics'

const { DropdownMenu, DropdownMenuTrigger, DropdownMenuContent, DropdownMenuItem, Tooltip, TooltipProvider } = ui

export function StudioToolbar({ autosave }: { autosave: ReturnType<typeof useAutosave> }) {
    const name = useStudioStore((s) => s.name)
    const setName = useStudioStore((s) => s.setName)
    const enabled = useStudioStore((s) => s.enabled)
    const workflowId = useStudioStore((s) => s.workflowId)
    const starterId = useStudioStore((s) => s.starterId)
    const hasSession = useExecutionStore((s) => s.sessionWorkflowId === workflowId)
    const publishedSnapshot = useStudioStore((s) => s.publishedSnapshot)
    const version = useStudioStore((s) => s.version)
    const cancelDraftChanges = useStudioStore((s) => s.cancelDraftChanges)
    const locked = useStudioStore((s) => s.canvas.isLocked)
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
    const { status: autosaveStatus, error: saveError, flush } = autosave

    const handlePublish = async () => {
        if (!workflowId) return
        try {
            // Flush any pending draft saves before publishing
            if (!(await flush()) || useStudioStore.getState().workflowId !== workflowId) {
                toast.error('Save the current draft before publishing')
                return
            }
            const { nodes, edges, viewport, name, description } = useStudioStore.getState()
            const res = await publishWorkflow.mutateAsync(workflowId)
            const current = useStudioStore.getState()
            if (res.workflow && current.workflowId === workflowId) {
                // Edits made while publishing are a new draft. Keep them in
                // the editor, and let Cancel return to the submitted graph.
                const published = { nodes, edges, viewport, name, description, enabled: true, version: res.publishedVersion || res.workflow.version }
                const result = publicationState(current, published)
                useStudioStore.setState({ ...result, ...(result.enabled && { past: [], future: [] }) })
            }
        } catch (error) {
            const state = useStudioStore.getState()
            if (state.workflowId !== workflowId) return
            const message = error instanceof Error ? error.message : 'Failed to publish workflow'
            if (message.includes('workflow is not ready to publish')) {
                const issues = inspectGraph(state.nodes, state.edges, '', {}, true)
                const issue = issues.find((item) => item.nodeId && message.includes(state.nodes.find((n) => n.id === item.nodeId)?.data.label || item.nodeId))
                    ?? issues.find((item) => item.nodeId)
                if (issue?.nodeId) state.selectNode(issue.nodeId)
            }
            toast.error(message)
        }
    }

    const handleMoveToDraft = async () => {
        if (!workflowId) return
        try {
            const res = await unpublishWorkflow.mutateAsync(workflowId)
            if (res.workflow && useStudioStore.getState().workflowId === workflowId) {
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
            toast.error(error instanceof Error ? error.message : 'Failed to move workflow to draft')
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

    // The editor's one row: back to the list, the workflow's name and link,
    // then save state, history, undo and redo, settings, Test and Publish.
    return (
        <div className="flex w-full shrink-0 items-center gap-1.5 px-3 py-1.5 es-rule-b max-xl:flex-wrap max-sm:gap-x-1">
            <Link to="/deployments/studio" className={cn(QUIET_BUTTON, 'focus-visible:ring-inset')}>
                <ArrowLeft />
                Workflows
            </Link>
            <ToolbarDivider />

            <Input
                value={name}
                onChange={(e) => {
                    setName(e.target.value)
                }}
                aria-label="Workflow name"
                maxLength={255}
                aria-invalid={autosaveStatus === 'error'}
                className="h-7 w-56 min-w-0 text-[13px] max-sm:w-0 max-sm:flex-1"
                placeholder="Workflow name"
            />

            {workflowId && (
                <button
                    type="button"
                    title="Copy workflow link"
                    onClick={() => handleCopy(`${window.location.origin}/deployments/studio/${workflowId}`)}
                    className={cn(QUIET_BUTTON, 'min-w-0 font-mono text-xs max-sm:hidden')}
                >
                    <span className="truncate">{workflowId}</span>
                    {isCopied && <Check className="text-brand-main-300" />}
                </button>
            )}

            <div className="flex-1 max-sm:hidden" />

            <button className={QUIET_BUTTON} type="button" onClick={() => useStudioStore.getState().openResources('variables')} title="Variables and skills">
                <Braces aria-hidden />
                <span className="max-xl:sr-only">Resources</span>
            </button>
            {/* Save state: said quietly; only a failure takes colour. */}
            <span role="status" className="flex items-center gap-1.5 px-1 text-xs">
                {autosaveStatus === 'pending' && <span className="text-brand-main-400">Unsaved</span>}
                {autosaveStatus === 'saving' && (
                    <span className="flex items-center gap-1 text-brand-main-400">
                        <Loader2 className="size-3.5 animate-spin" />
                        Saving...
                    </span>
                )}
                {autosaveStatus === 'saved' && (
                    <span className="flex items-center gap-1 text-brand-main-400">
                        <Check className="size-3.5" />
                        Saved
                    </span>
                )}
                {autosaveStatus === 'error' && (
                    <TooltipProvider>
                        <Tooltip content={saveError?.message || 'Try saving this draft again'}>
                            <button type="button" onClick={() => void flush()} className="flex items-center gap-1 text-danger">
                                <CircleAlert className="size-3.5" />
                                Retry save
                            </button>
                        </Tooltip>
                    </TooltipProvider>
                )}
            </span>

            <div className="flex min-w-0 flex-wrap items-center gap-1.5 max-sm:w-full max-sm:gap-1">
                <QuietIconButton
                    label="Version history"
                    icon={<History className="size-3.5" />}
                    onClick={() => setIsVersionHistoryOpen(true)}
                    disabled={!workflowId}
                />
                <QuietIconButton
                    label="Undo"
                    tooltip="Undo (Ctrl+Z)"
                    icon={<Undo2 className="size-4" />}
                    onClick={undo}
                    disabled={locked || past.length === 0}
                />
                <QuietIconButton
                    label="Redo"
                    tooltip="Redo (Ctrl+Shift+Z)"
                    icon={<Redo2 className="size-4" />}
                    onClick={redo}
                    disabled={locked || future.length === 0}
                />
                <TooltipProvider>
                    <DropdownMenu>
                        <Tooltip content="Settings">
                            <DropdownMenuTrigger asChild>
                                <button type="button" aria-label="Settings" className={QUIET_ICON_BUTTON}>
                                    <Settings className="size-4" />
                                </button>
                            </DropdownMenuTrigger>
                        </Tooltip>
                        <DropdownMenuContent align="end" sideOffset={6} className="min-w-40">
                            <DropdownMenuItem
                                onSelect={() => useStudioStore.getState().openResources('variables')}
                                className="gap-2 text-[13px]"
                            >
                                <Braces className="size-3.5 text-brand-main-400" />
                                Variables and skills
                            </DropdownMenuItem>
                        </DropdownMenuContent>
                    </DropdownMenu>
                </TooltipProvider>

                <ToolbarDivider />

                {workflowId && (
                    <span
                        className="px-1"
                        title={publishedSnapshot ? 'Unpublished changes. Triggers run the published version.' : undefined}
                    >
                        <StateWord tone={published ? 'ok' : 'idle'} className="whitespace-nowrap text-xs">
                            {published ? `Published v${publishedSnapshot?.version ?? version}` : 'Draft'}
                        </StateWord>
                    </span>
                )}

                <Button
                    size="sm"
                    variant="outline"
                    className="h-7"
                    onClick={() => useExecutionStore.getState().openTestPanel()}
                    disabled={!workflowId}
                >
                    <Play className="size-3.5" />
                    Test{starterId && !hasSession && <span className="hidden xl:inline">example</span>}
                </Button>

                {workflowId && publishedSnapshot !== null && (
                    <>
                        <Button size="sm" variant="outline" className="h-7" onClick={cancelDraftChanges} disabled={busy}>
                            Cancel
                        </Button>
                        <Button size="sm" className="h-7" onClick={handlePublish} disabled={busy}>
                            {publishWorkflow.isPending && <Loader2 className="size-3.5 animate-spin" />}
                            Publish
                        </Button>
                    </>
                )}
                {workflowId && publishedSnapshot === null && enabled && (
                    <Button size="sm" variant="outline" className="h-7" onClick={handleMoveToDraft} disabled={busy}>
                        {unpublishWorkflow.isPending && <Loader2 className="size-3.5 animate-spin" />}
                        Move to draft
                    </Button>
                )}
                {workflowId && publishedSnapshot === null && !enabled && (
                    <Button size="sm" className="h-7" onClick={handlePublish} disabled={busy}>
                        {publishWorkflow.isPending && <Loader2 className="size-3.5 animate-spin" />}
                        Publish
                    </Button>
                )}
            </div>

            <VersionHistorySheet
                open={isVersionHistoryOpen}
                onOpenChange={setIsVersionHistoryOpen}
            />
            <VariablesSheet open={isVariablesPanelOpen} onOpenChange={setVariablesPanelOpen} />
        </div>
    )
}
