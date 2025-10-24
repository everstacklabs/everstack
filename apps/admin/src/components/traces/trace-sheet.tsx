import { ui } from '@everstack/ui'
import type { Trace } from '@everstack/proto/everstack/traces/v1/traces_pb'
import { useState } from 'react'
import { TraceTreeView } from './trace-tree-view'
import { TraceTimeline } from './trace-timeline'
import { TraceOverview } from './trace-overview'

const { Tabs, TabsContent, TabsList, TabsTrigger, ResizablePanel, ResizablePanelGroup, ResizableHandle } = ui

interface TraceSheetProps {
    trace: Trace
    traces: Trace[]
}

export function TraceSheet({ trace }: TraceSheetProps) {
    const [activeTab, setActiveTab] = useState<'overview' | 'tree' | 'timeline'>('overview')

    return (
        <ResizablePanelGroup direction="horizontal" className="flex-1 flex-col h-full">
            <ResizablePanel className='max-w-1/3'>
                <Tabs value={activeTab} onValueChange={(value) => setActiveTab(value as 'overview' | 'tree' | 'timeline')}>
                    <TabsList className="w-full grid grid-cols-2 mt-4">
                        <TabsTrigger value="overview">Overview</TabsTrigger>
                        <TabsTrigger value="timeline">Timeline</TabsTrigger>
                    </TabsList>
                    <TraceTreeView traceId={trace.traceId} />
                </Tabs>
            </ResizablePanel>
            <ResizableHandle />
            <ResizablePanel className='overflow-y-auto scrollbar-macos space-y-4'>
                <Tabs value={activeTab} onValueChange={(value) => setActiveTab(value as 'overview' | 'tree' | 'timeline')}>
                    <TabsContent value="overview" className="flex-1 overflow-auto my-4">
                        <TraceOverview trace={trace} />
                    </TabsContent>
                    <TabsContent value="timeline" className="flex-1 overflow-auto my-4">
                        <TraceTimeline traceId={trace.traceId} />
                    </TabsContent>
                </Tabs>
            </ResizablePanel>
        </ResizablePanelGroup>
    )
}


