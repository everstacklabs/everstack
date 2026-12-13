import { owner, isResource } from '../utils/agent-bindings'
import { useExecutionStore } from '@/stores/execution-store'
import { useCallback } from 'react'
import { Settings, Copy, Trash2, Play } from 'lucide-react'
import { ui } from '@everstack/ui'
import { useStudioStore } from '@/stores/studio-store'

const {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuSeparator,
    DropdownMenuShortcut,
} = ui

export interface NodeContextMenuState {
    nodeId: string
    x: number
    y: number
}

interface NodeContextMenuProps {
    menu: NodeContextMenuState | null
    onClose: () => void
}

export function NodeContextMenu({ menu, onClose }: NodeContextMenuProps) {
    const testThrough = useExecutionStore((s) => s.testThrough)
    const running = useExecutionStore((s) => s.isExecuting)
    const workflowId = useStudioStore((s) => s.workflowId)
    const selectNode = useStudioStore((s) => s.selectNode)
    const duplicateNode = useStudioStore((s) => s.duplicateNode)
    const removeNode = useStudioStore((s) => s.removeNode)

    const type = useStudioStore((s) => s.nodes.find((n) => n.id === menu?.nodeId)?.data.nodeType)
    const parent = useStudioStore((s) => owner(menu?.nodeId ?? '', s.edges)?.source)
    const resource = !!type && isResource(type)
    const direct = type === 'agentTool' && !!parent
    const testId = direct ? menu?.nodeId : resource ? parent : menu?.nodeId

    const handleSettings = useCallback(() => {
        if (menu) selectNode(menu.nodeId)
        onClose()
    }, [menu, selectNode, onClose])

    const handleDuplicate = useCallback(() => {
        if (menu) duplicateNode(menu.nodeId)
        onClose()
    }, [menu, duplicateNode, onClose])

    const handleDelete = useCallback(() => {
        if (menu) removeNode(menu.nodeId)
        onClose()
    }, [menu, removeNode, onClose])

    return (
        <DropdownMenu open={!!menu} onOpenChange={(open) => { if (!open) onClose() }}>
            <DropdownMenuContent
                className="w-48 bg-brand-main-600 border-brand-main-500 text-brand-main-100"
                style={{
                    position: 'fixed',
                    left: menu?.x ?? 0,
                    top: menu?.y ?? 0,
                }}
                side="bottom"
                align="start"
                sideOffset={0}
            >
                <DropdownMenuItem
                    onSelect={handleSettings}
                    className="text-brand-main-50 border border-transparent hover:border-[var(--es-edge-strong)] hover:bg-[var(--es-hover)]"
                >
                    <Settings className="h-4 w-4 text-brand-main-300" />
                    Settings
                </DropdownMenuItem>
                <DropdownMenuItem disabled={!workflowId || running || !testId} onSelect={() => {
                    if (testId) testThrough(testId)
                    onClose()
                }}>
                    <Play className="size-4 text-brand-main-300" />
                    {direct ? 'Test tool' : resource ? 'Test agent' : 'Test here'}
                </DropdownMenuItem>
                <DropdownMenuItem
                    disabled={resource}
                    onSelect={handleDuplicate}
                    className="text-brand-main-50 border border-transparent hover:border-[var(--es-edge-strong)] hover:bg-[var(--es-hover)]"
                >
                    <Copy className="h-4 w-4 text-brand-main-300" />
                    Duplicate
                </DropdownMenuItem>
                <DropdownMenuSeparator className="bg-brand-main-500" />
                <DropdownMenuItem
                    onSelect={handleDelete}
                    className="text-danger border border-transparent hover:border-danger-border hover:bg-danger-surface flex items-center gap-2"
                >
                    <Trash2 className="h-4 w-4" />
                    Delete
                    <DropdownMenuShortcut className="text-brand-main-300">
                        ⌫
                    </DropdownMenuShortcut>
                </DropdownMenuItem>
            </DropdownMenuContent>
        </DropdownMenu>
    )
}
