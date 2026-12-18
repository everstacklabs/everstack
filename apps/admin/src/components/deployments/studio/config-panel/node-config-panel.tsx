import { nodeTone } from '../canvas/node-appearance'
import { RuleIcon } from '@everstack/ui/rows'
import { owner, isResource } from '../utils/agent-bindings'
import { ResourceOwner } from './config-forms/agent-resources'
import { motion, useReducedMotion } from 'framer-motion'
import { Play, Trash2, X } from 'lucide-react'
import { Input } from '@everstack/ui/components'
import { useStudioStore } from '@/stores/studio-store'
import type { StudioNodeData, NodeConfig } from '../types'
import { useExecutionStore } from '@/stores/execution-store'
import { Toggle, hint, small } from './fields'
import { NODE_REGISTRY, canRouteErrors } from '../node-registry'
import { ConfigFormForType } from './config-forms'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'

export function NodeConfigPanel() {
    const reducedMotion = useReducedMotion()
    const workflowId = useStudioStore((s) => s.workflowId)
    const testThrough = useExecutionStore((s) => s.testThrough)
    const running = useExecutionStore((s) => s.isExecuting)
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

    const resource = nodeData && isResource(nodeData.nodeType)
    const parentId = useStudioStore((s) => owner(selectedNodeId ?? '', s.edges)?.source)
    const direct = nodeData?.nodeType === 'agentTool' && !!parentId
    const testId = direct ? selectedNodeId : resource ? parentId : selectedNodeId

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

    return (
        <>
            {isOpen && selectedNode && nodeData && meta && (
                <motion.div key={selectedNode.id}
                    initial={reducedMotion ? false : { x: 12, opacity: 0 }}
                    data-studio-inspector=""
                    animate={{ x: 0, opacity: 1 }}
                    transition={{ duration: 0.14, ease: 'easeOut' }}
                    className="es-raised absolute right-0 top-0 bottom-0 w-[min(368px,100%)] overflow-y-auto z-20"
                >
                    {/* Header */}
                    <div className="sticky top-0 z-10 flex items-center justify-between gap-1 bg-brand-main-900 px-3 py-2 es-rule-b">
                        <div className="flex items-center gap-2">
                            <RuleIcon icon={<meta.Icon aria-hidden className="size-4" style={{ color: nodeTone(meta.type) }} />} />
                            <span className="text-[13px] font-medium text-brand-main-50">{meta.label}</span>
                        </div>
                        <div className="flex items-center gap-1">
                            <button type="button" className={small} disabled={!workflowId || !testId || running}
                                onClick={() => testId && testThrough(testId)} title="Run up to this step">
                                <Play aria-hidden />{direct ? 'Test tool' : resource ? 'Test agent' : 'Test here'}
                            </button>
                            <QuietIconButton
                                label="Delete node"
                                icon={<Trash2 className="size-4" />}
                                onClick={() => selectedNodeId && removeNode(selectedNodeId)}
                            />
                            <QuietIconButton
                                label="Close"
                                icon={<X className="size-4" />}
                                onClick={() => selectNode(null)}
                            />
                        </div>
                    </div>

                    {resource && <ResourceOwner id={selectedNode.id} />}

                    {/* Node label */}
                    <div className="px-4 py-3 es-rule-b">
                        <label htmlFor="studio-node-label" className="text-xs text-brand-main-400 mb-1 block">Label</label>
                        <Input
                            id="studio-node-label"
                            value={nodeData.label}
                            onChange={(e) => handleLabelChange(e.target.value)}
                            className="h-8 text-[13px]"
                        />
                    </div>

                    {/* Config form */}
                    <div className="px-4 py-4">
                        <ConfigFormForType
                            nodeType={nodeData.nodeType}
                            config={nodeData.config}
                            onChange={handleConfigChange}
                        />
                    </div>
                    {canRouteErrors.has(nodeData.nodeType) && <div className="space-y-2 border-t border-[var(--es-edge)] px-4 py-3">
                        <Toggle label="Route failures to an error branch"
                            checked={'onError' in nodeData.config && nodeData.config.onError === 'branch'}
                            onChange={(enabled) => handleConfigChange({ ...nodeData.config, onError: enabled ? 'branch' : 'stop' } as NodeConfig)} />
                        <p className={hint}>Connect Error to handle a failure with <code>$prev.error</code>. Recovered runs discard pending state writes.</p>
                    </div>}
                </motion.div>
            )}
        </>
    )
}
