import { useLayoutEffect } from 'react'
import { useStudioStore } from '@/stores/studio-store'
import { ui, useMediaQuery } from '@everstack/ui'
import { useAutosave } from '@/hooks/deployments/use-autosave'
import { StudioToolbar } from './studio-toolbar'
import { StudioContent } from './studio-content'
import { useStudioKeyboard } from '../hooks/use-studio-keyboard'
import { ChatPanelContent } from '../chat/chat-panel'
import { useExecutionStore, watchTestDefinition } from '@/stores/execution-store'
import { VersionPreviewLayout } from './version-preview-layout'

const { ResizablePanelGroup, ResizablePanel, ResizableHandle } = ui

interface StudioLayoutProps {
    previewVersion?: number | null
}

export function StudioLayout({ previewVersion = null }: StudioLayoutProps) {
    useStudioKeyboard(previewVersion === null)
    const autosave = useAutosave()
    const { isDesktop } = useMediaQuery()
    const workflowId = useStudioStore((s) => s.workflowId)
    const tenantId = useStudioStore((s) => s.tenantId)
    useLayoutEffect(() => {
        const reset = useExecutionStore.getState().reset
        reset()
        const unsubscribe = watchTestDefinition()
        return () => { unsubscribe(); reset() }
    }, [workflowId, tenantId])
    const isTestPanelOpen = useExecutionStore((s) => s.isTestPanelOpen)
    const panelPosition = useExecutionStore((s) => s.panelPosition)

    if (previewVersion !== null) {
        return <VersionPreviewLayout previewVersion={previewVersion} />
    }

    if (!isTestPanelOpen) {
        return (
            <div className="flex h-full min-h-0 flex-col">
                <StudioToolbar autosave={autosave} />
                <div className="flex flex-1 h-full overflow-hidden">
                    <div className="flex flex-1 flex-col overflow-hidden">
                        <StudioContent />
                    </div>
                </div>
            </div>
        )
    }

    if (!isDesktop || panelPosition === 'bottom') {
        return (
            <div className="flex h-full min-h-0 flex-col">
                <StudioToolbar autosave={autosave} />
                <ResizablePanelGroup
                    key="bottom"
                    direction="vertical"
                    className="flex-1 overflow-hidden"
                >
                    <ResizablePanel defaultSize={60} minSize={30}>
                        <div className="flex flex-1 flex-col overflow-hidden h-full">
                            <StudioContent />
                        </div>
                    </ResizablePanel>
                    <ResizableHandle />
                    <ResizablePanel defaultSize={40} minSize={20} maxSize={60}>
                        <ChatPanelContent layout="bottom" />
                    </ResizablePanel>
                </ResizablePanelGroup>
            </div>
        )
    }

    // Right position (default)
    return (
        <div className="flex h-full min-h-0 flex-col">
            <StudioToolbar autosave={autosave} />
            <ResizablePanelGroup
                key="right"
                direction="horizontal"
                className="flex-1 overflow-hidden"
            >
                <ResizablePanel defaultSize={63} minSize={36}>
                    <div className="flex flex-1 flex-col overflow-hidden h-full">
                        <StudioContent />
                    </div>
                </ResizablePanel>
                <ResizableHandle />
                <ResizablePanel defaultSize={37} minSize={26} maxSize={60} className="border-l border-[var(--es-edge)]">
                    <ChatPanelContent layout="right" />
                </ResizablePanel>
            </ResizablePanelGroup>
        </div>
    )
}
