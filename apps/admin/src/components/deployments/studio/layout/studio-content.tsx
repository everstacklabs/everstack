import { ReactFlowProvider } from '@xyflow/react'
import { StarterChooser } from './starter-chooser'
import { NodePalette } from '../palette/node-palette'
import { StudioCanvas, ReactFlowInstanceContext } from '../canvas/studio-canvas'
import { NodeConfigPanel } from '../config-panel/node-config-panel'
import { useRef } from 'react'
import type { ReactFlowInstance } from '@xyflow/react'
import type { StudioNode, StudioEdge } from '../types'

export function StudioContent() {
    const reactFlowInstance = useRef<ReactFlowInstance<StudioNode, StudioEdge> | null>(null)

    return (
        <ReactFlowProvider>
            <ReactFlowInstanceContext.Provider value={reactFlowInstance}>
                <div className="relative flex min-h-0 min-w-0 flex-1 overflow-hidden">
                    <NodePalette />
                    <div className="relative min-w-0 flex-1">
                        <StudioCanvas />
                        <StarterChooser />
                        <NodeConfigPanel />
                    </div>
                </div>
            </ReactFlowInstanceContext.Provider>
        </ReactFlowProvider>
    )
}
