import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Braces } from 'lucide-react'
import { useState } from 'react'
import { Icon } from '@iconify/react'
import { ui } from '@everstack/ui'
import { useStudioStore } from '@/stores/studio-store'
import { QUIET_BUTTON, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'

const { Sheet, SheetContent, SheetHeader, SheetTitle, Input } = ui

interface VariablesSheetProps {
    open: boolean
    onOpenChange: (open: boolean) => void
}

function VariableRow({
    entryKey,
    value,
    onKeyChange,
    onValueChange,
    onRemove,
    onBlur,
}: {
    entryKey: string
    value: string
    onKeyChange: (newKey: string) => void
    onValueChange: (newValue: string) => void
    onRemove: () => void
    onBlur?: () => void
}) {
    return (
        <div className="flex items-center gap-2">
            <Input
                value={entryKey}
                onChange={(e) => onKeyChange(e.target.value)}
                onBlur={onBlur}
                placeholder="Key"
                className="h-8 flex-1 text-[13px]"
            />
            <Input
                value={value}
                onChange={(e) => onValueChange(e.target.value)}
                onBlur={onBlur}
                placeholder="Value"
                className="h-8 flex-1 text-[13px]"
            />
            <QuietIconButton
                label="Remove variable"
                icon={<Icon icon="lucide:x" className="size-4" />}
                onClick={onRemove}
            />
        </div>
    )
}

export function VariablesSheet({ open, onOpenChange }: VariablesSheetProps) {
    const variables = useStudioStore((s) => s.variables)
    const sessionVariables = useStudioStore((s) => s.sessionVariables)
    const setVariable = useStudioStore((s) => s.setVariable)
    const removeVariable = useStudioStore((s) => s.removeVariable)
    const setSessionVariable = useStudioStore((s) => s.setSessionVariable)
    const removeSessionVariable = useStudioStore((s) => s.removeSessionVariable)
    const clearSessionVariables = useStudioStore((s) => s.clearSessionVariables)

    // Track draft rows that haven't been committed to the store yet
    const [draftWorkflowRows, setDraftWorkflowRows] = useState<{ key: string; value: string }[]>([])
    const [draftSessionRows, setDraftSessionRows] = useState<{ key: string; value: string }[]>([])

    const workflowEntries = Object.entries(variables)
    const sessionEntries = Object.entries(sessionVariables)

    const commitWorkflowDraft = (idx: number) => {
        const draft = draftWorkflowRows[idx]
        if (!draft) return
        if (draft.key.trim()) {
            setVariable(draft.key.trim(), draft.value)
            setDraftWorkflowRows((prev) => prev.filter((_, i) => i !== idx))
        }
    }

    const commitSessionDraft = (idx: number) => {
        const draft = draftSessionRows[idx]
        if (!draft) return
        if (draft.key.trim()) {
            setSessionVariable(draft.key.trim(), draft.value)
            setDraftSessionRows((prev) => prev.filter((_, i) => i !== idx))
        }
    }

    const handleAddWorkflowRow = () => {
        setDraftWorkflowRows((prev) => [...prev, { key: '', value: '' }])
    }

    const handleAddSessionRow = () => {
        setDraftSessionRows((prev) => [...prev, { key: '', value: '' }])
    }

    const handleWorkflowKeyChange = (oldKey: string, newKey: string) => {
        const val = variables[oldKey] ?? ''
        removeVariable(oldKey)
        if (newKey.trim()) {
            setVariable(newKey.trim(), val)
        }
    }

    const handleSessionKeyChange = (oldKey: string, newKey: string) => {
        const val = sessionVariables[oldKey] ?? ''
        removeSessionVariable(oldKey)
        if (newKey.trim()) {
            setSessionVariable(newKey.trim(), val)
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <SheetContent className="w-full sm:max-w-sm flex flex-col">
                <SheetHeader className="flex items-center space-x-2">
                    <SheetTitle className="text-sm font-medium text-brand-main-50 flex items-center gap-2">
                        <Icon icon="lucide:braces" className="size-4 text-brand-main-400" />
                        Variables
                    </SheetTitle>
                </SheetHeader>

                <div className="flex-1 overflow-y-auto px-4 py-3 space-y-6">
                    {/* Workflow Variables Section */}
                    <div>
                        <h3 className="text-[13px] font-medium text-brand-main-200 mb-1">
                            Workflow variables
                        </h3>
                        {(workflowEntries.length > 0 || draftWorkflowRows.length > 0) && (
                            <p className="text-xs text-brand-main-400 mb-3">
                                Persisted with the workflow and available across sessions.
                            </p>
                        )}

                        {workflowEntries.length === 0 && draftWorkflowRows.length === 0 && (
                            <ListEmpty compact icon={Braces} title="No workflow variables">
                                Add a variable to share a value across sessions.
                            </ListEmpty>
                        )}

                        <div className="space-y-2">
                            {workflowEntries.map(([key, value]) => (
                                <VariableRow
                                    key={key}
                                    entryKey={key}
                                    value={value}
                                    onKeyChange={(newKey) => handleWorkflowKeyChange(key, newKey)}
                                    onValueChange={(newValue) => setVariable(key, newValue)}
                                    onRemove={() => removeVariable(key)}
                                />
                            ))}

                            {draftWorkflowRows.map((draft, idx) => (
                                <VariableRow
                                    key={`draft-wf-${idx}`}
                                    entryKey={draft.key}
                                    value={draft.value}
                                    onKeyChange={(newKey) => {
                                        setDraftWorkflowRows((prev) =>
                                            prev.map((r, i) => (i === idx ? { ...r, key: newKey } : r))
                                        )
                                    }}
                                    onValueChange={(newValue) => {
                                        setDraftWorkflowRows((prev) =>
                                            prev.map((r, i) => (i === idx ? { ...r, value: newValue } : r))
                                        )
                                    }}
                                    onRemove={() => {
                                        setDraftWorkflowRows((prev) => prev.filter((_, i) => i !== idx))
                                    }}
                                    onBlur={() => commitWorkflowDraft(idx)}
                                />
                            ))}
                        </div>

                        <button
                            type="button"
                            onClick={handleAddWorkflowRow}
                            className={cn(QUIET_BUTTON, '-ml-2 mt-2 text-xs')}
                        >
                            <Icon icon="lucide:plus" />
                            Add variable
                        </button>
                    </div>

                    {/* Divider */}
                    <div className="border-t border-[var(--es-edge)]" />

                    {/* Session Overrides Section */}
                    <div>
                        <div className="flex h-7 items-center justify-between mb-1">
                            <h3 className="text-[13px] font-medium text-brand-main-200">
                                Session overrides
                            </h3>
                            {sessionEntries.length > 0 && (
                                <button
                                    type="button"
                                    onClick={clearSessionVariables}
                                    className={cn(QUIET_BUTTON, 'text-xs')}
                                >
                                    Clear all
                                </button>
                            )}
                        </div>
                        {(sessionEntries.length > 0 || draftSessionRows.length > 0) && (
                            <p className="text-xs text-brand-main-400 mb-3">
                                Temporary overrides for this session only. Cleared on reload.
                            </p>
                        )}

                        {sessionEntries.length === 0 && draftSessionRows.length === 0 && (
                            <ListEmpty compact icon={Braces} title="No session overrides">
                                Add an override to use a different value for this session.
                            </ListEmpty>
                        )}

                        <div className="space-y-2">
                            {sessionEntries.map(([key, value]) => (
                                <VariableRow
                                    key={key}
                                    entryKey={key}
                                    value={value}
                                    onKeyChange={(newKey) => handleSessionKeyChange(key, newKey)}
                                    onValueChange={(newValue) => setSessionVariable(key, newValue)}
                                    onRemove={() => removeSessionVariable(key)}
                                />
                            ))}

                            {draftSessionRows.map((draft, idx) => (
                                <VariableRow
                                    key={`draft-sess-${idx}`}
                                    entryKey={draft.key}
                                    value={draft.value}
                                    onKeyChange={(newKey) => {
                                        setDraftSessionRows((prev) =>
                                            prev.map((r, i) => (i === idx ? { ...r, key: newKey } : r))
                                        )
                                    }}
                                    onValueChange={(newValue) => {
                                        setDraftSessionRows((prev) =>
                                            prev.map((r, i) => (i === idx ? { ...r, value: newValue } : r))
                                        )
                                    }}
                                    onRemove={() => {
                                        setDraftSessionRows((prev) => prev.filter((_, i) => i !== idx))
                                    }}
                                    onBlur={() => commitSessionDraft(idx)}
                                />
                            ))}
                        </div>

                        <button
                            type="button"
                            onClick={handleAddSessionRow}
                            className={cn(QUIET_BUTTON, '-ml-2 mt-2 text-xs')}
                        >
                            <Icon icon="lucide:plus" />
                            Add override
                        </button>
                    </div>
                </div>
            </SheetContent>
        </Sheet>
    )
}
