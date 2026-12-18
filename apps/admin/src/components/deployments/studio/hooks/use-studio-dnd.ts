import { agentToolKind } from '../utils/agent-tools'
import { isResource } from '../utils/agent-bindings'
import { useCallback, type MutableRefObject, type DragEvent } from 'react'
import type { ReactFlowInstance } from '@xyflow/react'
import { useStudioStore } from '@/stores/studio-store'
import { NODE_REGISTRY } from '../node-registry'
import { readPreset } from '../utils/action-presets'
import type { StudioNodeType, StudioNode, StudioEdge } from '../types'

export function useStudioDnd(reactFlowInstance: MutableRefObject<ReactFlowInstance<StudioNode, StudioEdge> | null>) {
    const addNode = useStudioStore((s) => s.addNode)

    const onDragOver = useCallback((event: DragEvent) => {
        event.preventDefault()
        event.dataTransfer.dropEffect = 'move'
    }, [])

    const onDrop = useCallback(
        (event: DragEvent) => {
            event.preventDefault()

            const nodeType = event.dataTransfer.getData('application/studio-node-type') as StudioNodeType
            if (!Object.hasOwn(NODE_REGISTRY, nodeType) || isResource(nodeType)) return
            const preset = readPreset(event.dataTransfer.getData('application/studio-action'))
            const owner = (event.target as HTMLElement).closest<HTMLElement>('[data-studio-agent]')?.dataset.studioAgent
            if (owner && agentToolKind(nodeType)) {
                useStudioStore.getState().connectResource(owner, 'ai:tool', { kind: nodeType, preset })
                return
            }

            const instance = reactFlowInstance.current
            if (!instance) return

            const position = instance.screenToFlowPosition({
                x: event.clientX,
                y: event.clientY,
            })

            addNode(nodeType, position, preset)
        },
        [addNode, reactFlowInstance]
    )

    return { onDragOver, onDrop }
}
