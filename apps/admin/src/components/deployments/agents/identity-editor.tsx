import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { useState, useCallback, type KeyboardEvent } from 'react'
import { useUpdateAgent } from '@/hooks/deployments/use-agents'
import { toast } from '@everstack/ui/components'
import Editor, { type Monaco } from '@monaco-editor/react'
import { type editor } from 'monaco-editor'
import { ui } from '@everstack/ui'
import { AgentMarkdown } from './agent-markdown'

export const IDENTITY_FILES = [
    { key: 'soulMd', label: 'SOUL.md', placeholder: '# Soul\n\nDefine the core personality, values, and behavioral principles for this agent...' },
    { key: 'identityMd', label: 'IDENTITY.md', placeholder: '# Identity\n\nDescribe who this agent is, its background, and how it presents itself...' },
    { key: 'userMd', label: 'USER.md', placeholder: '# User\n\nSpecify user preferences, context, and interaction guidelines...' },
    { key: 'roleMd', label: 'ROLE.md', placeholder: '# Role\n\nDefine role-specific instructions, responsibilities, and constraints...' },
] as const

const materialOceanTheme: editor.IStandaloneThemeData = {
    base: 'vs-dark',
    inherit: true,
    rules: [
        { token: 'comment', foreground: '546E7A', fontStyle: 'italic' },
        { token: 'keyword', foreground: 'C792EA' },
        { token: 'string', foreground: 'C3E88D' },
        { token: 'number', foreground: 'F78C6C' },
        { token: 'type', foreground: 'FFCB6B' },
        { token: 'delimiter', foreground: '89DDFF' },
    ],
    colors: {
        'editor.background': '#0F111A',
        'editor.foreground': '#BABED8',
        'editor.lineHighlightBackground': '#1F2233',
        'editor.selectionBackground': '#3C435E',
        'editorCursor.foreground': '#FFCC00',
        'editorWhitespace.foreground': '#4B5263',
        'editorLineNumber.foreground': '#4B5263',
        'editorLineNumber.activeForeground': '#A6ACCD',
        'editorIndentGuide.background': '#4B526340',
        'editorIndentGuide.activeBackground': '#4B5263',
    },
}

export type IdentityKey = typeof IDENTITY_FILES[number]['key']
type IdentityState = Record<IdentityKey, string>

interface IdentityEditorProps {
    agentId: string
    identity?: { soulMd?: string; identityMd?: string; userMd?: string; roleMd?: string }
    activeFile: IdentityKey
    onFileChange: (file: IdentityKey) => void
    /** False for a role that can read the files but not change them. */
    canEdit?: boolean
}

// The four identity files in one editor: a row of file tabs, Edit or
// Preview, and Save. Cmd/Ctrl+S saves while the editor has focus, so the
// shortcut never fires from elsewhere on the settings page.
export function IdentityEditor({ agentId, identity, activeFile, onFileChange, canEdit = true }: IdentityEditorProps) {
    const { Button, Tabs, TabsTrigger } = ui
    const chartMode = ui.useChartMode()
    const updateMutation = useUpdateAgent()
    const [viewMode, setViewMode] = useState<'edit' | 'preview'>('edit')
    const [values, setValues] = useState<IdentityState>({
        soulMd: identity?.soulMd ?? '',
        identityMd: identity?.identityMd ?? '',
        userMd: identity?.userMd ?? '',
        roleMd: identity?.roleMd ?? '',
    })

    const handleEditorWillMount = useCallback((monaco: Monaco) => {
        monaco.editor.defineTheme('material-ocean', materialOceanTheme)
    }, [])

    const handleChange = useCallback((key: IdentityKey) => (newValue: string | undefined) => {
        if (newValue !== undefined) {
            setValues((prev) => ({ ...prev, [key]: newValue }))
        }
    }, [])

    const handleSave = useCallback(() => {
        if (!canEdit || updateMutation.isPending) return
        updateMutation.mutate(
            { id: agentId, identity: values },
            {
                onSuccess: () => toast.success('Identity files updated'),
                onError: (e) => toast.error(`Failed: ${e.message}`),
            },
        )
    }, [agentId, values, updateMutation, canEdit])

    const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
        const isSaveShortcut = (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's'
        if (!isSaveShortcut) return
        event.preventDefault()
        handleSave()
    }

    const activeFileMeta = IDENTITY_FILES.find((f) => f.key === activeFile)
    const previewContent = values[activeFile].trim()
        ? values[activeFile]
        : activeFileMeta?.placeholder ?? ''

    return (
        <div onKeyDownCapture={onKeyDown} className="flex h-full min-h-0 flex-col overflow-hidden rounded-lg border border-[var(--es-edge)]">
            <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-[var(--es-edge)] px-2 py-1.5">
                <Tabs value={activeFile} onValueChange={(value) => onFileChange(value as IdentityKey)}>
                    <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                        {IDENTITY_FILES.map((file) => (
                            <TabsTrigger key={file.key} value={file.key} className={`${SEGMENTED_TRIGGER_CLASS} font-mono text-xs`}>
                                {file.label}
                            </TabsTrigger>
                        ))}
                    </SlidingTabsList>
                </Tabs>
                <div className="flex items-center gap-2">
                    <Tabs value={viewMode} onValueChange={(value) => setViewMode(value as 'edit' | 'preview')}>
                        <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                            <TabsTrigger className={`${SEGMENTED_TRIGGER_CLASS} text-xs`} value="edit">{canEdit ? 'Edit' : 'Source'}</TabsTrigger>
                            <TabsTrigger className={`${SEGMENTED_TRIGGER_CLASS} text-xs`} value="preview">Preview</TabsTrigger>
                        </SlidingTabsList>
                    </Tabs>
                    {canEdit && (
                        <Button type="button" size="sm" variant="outline" disabled={updateMutation.isPending} onClick={handleSave}>
                            {updateMutation.isPending ? 'Saving…' : 'Save files'}
                        </Button>
                    )}
                </div>
            </div>
            <div className="min-h-0 flex-1">
                {viewMode === 'edit' ? (
                    <Editor
                        key={activeFile}
                        defaultLanguage="markdown"
                        language="markdown"
                        value={values[activeFile]}
                        onChange={handleChange(activeFile)}
                        beforeMount={handleEditorWillMount}
                        theme={chartMode === 'light' ? 'vs' : 'material-ocean'}
                        options={{
                            automaticLayout: true,
                            readOnly: !canEdit,
                            minimap: { enabled: false },
                            scrollBeyondLastLine: false,
                            fontSize: 13,
                            lineNumbers: 'on',
                            renderLineHighlight: 'all',
                            wordWrap: 'on',
                            wrappingIndent: 'same',
                            scrollbar: { vertical: 'auto', horizontal: 'auto', useShadows: false },
                            folding: true,
                            quickSuggestions: false,
                            suggestOnTriggerCharacters: false,
                            padding: { top: 12, bottom: 12 },
                        }}
                    />
                ) : (
                    <div className="h-full overflow-y-auto p-4 scrollbar-macos">
                        <AgentMarkdown variant="chat">{previewContent}</AgentMarkdown>
                    </div>
                )}
            </div>
        </div>
    )
}
