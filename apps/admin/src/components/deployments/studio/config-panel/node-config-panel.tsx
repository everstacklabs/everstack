import { AnimatePresence, motion } from 'framer-motion'
import { Icon } from '@iconify/react'
import { Input } from '@everstacklabs/ui/components'
import { useStudioStore } from '@/stores/studio-store'
import type { StudioNodeData, NodeConfig } from '../types'
import { NODE_REGISTRY } from '../node-registry'
import { ConfigFormForType } from './config-forms'

export function NodeConfigPanel() {
    const selectedNodeId = useStudioStore((s) => s.selectedNodeId)
    const isOpen = useStudioStore((s) => s.isConfigPanelOpen)
    const nodes = useStudioStore((s) => s.nodes)
    const selectNode = useStudioStore((s) => s.selectNode)
    const updateNodeConfig = useStudioStore((s) => s.updateNodeConfig)
    const updateNodeLabel = useStudioStore((s) => s.updateNodeLabel)
    const removeNode = useStudioStore((s) => s.removeNode)

    const selectedNode = selectedNodeId
        ? nodes.find((n) => n.id === selectedNodeId)
        : null
    const nodeData = selectedNode?.data as StudioNodeData | undefined
    const meta = nodeData ? NODE_REGISTRY[nodeData.nodeType] : null

    const handleConfigChange = (config: NodeConfig) => {
        if (selectedNodeId) {
            updateNodeConfig(selectedNodeId, config)
        }
    }

    const handleLabelChange = (label: string) => {
        if (selectedNodeId) {
            updateNodeLabel(selectedNodeId, label)
        }
    }

}
