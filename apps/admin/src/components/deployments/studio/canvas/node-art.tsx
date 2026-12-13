import { nodeTone } from './node-appearance'
import { RuleIcon } from '@everstack/ui/rows'
import { getProviderAsset } from '@/components/providers/provider-icon'
import { NODE_REGISTRY } from '../node-registry'
import type { AutomationConfigs, ProviderConfig, StudioNodeData } from '../types'

// The provider mark already identifies qualified models. Keep the full id
// on the resource tooltip and leave unrecognized aliases intact.
export function modelCaption(model: unknown) {
    if (typeof model !== 'string') return 'Choose a model'
    const index = model.indexOf('/')
    return index > 0 && index < model.length - 1 && getProviderAsset(model.slice(0, index)).type === 'image'
        ? model.slice(index + 1)
        : model
}

function providerKey({ nodeType, config }: StudioNodeData) {
    if (nodeType === 'provider') return (config as ProviderConfig).providerType
    if (nodeType === 'agentModel') {
        const model = (config as AutomationConfigs['agentModel']).model
        // Unqualified aliases need not correspond to a particular provider.
        return typeof model === 'string' && model.includes('/') ? model.split('/')[0] : ''
    }
    if (nodeType === 'tts' || nodeType === 'stt' || nodeType === 'voiceClone') return (config as { provider?: string }).provider
}

function Mark({ data }: { data: StudioNodeData }) {
    const { nodeType, config } = data
    const kind = nodeType === 'agentTool' ? (config as AutomationConfigs['agentTool']).kind : nodeType
    const provider = providerKey(data)
    const asset = typeof provider === 'string' && provider ? getProviderAsset(provider) : null
    if (asset?.type === 'image') {
        return <img aria-hidden draggable={false} className={asset.light ? 'size-4 studio-monochrome' : 'size-4'} alt="" src={asset.value} />
    }
    const { Icon } = Object.hasOwn(NODE_REGISTRY, kind) ? NODE_REGISTRY[kind] : NODE_REGISTRY[nodeType] ?? NODE_REGISTRY.start
    return <Icon aria-hidden className="size-4" style={{ color: nodeTone(nodeType) }} />
}

export function NodeMark({ data }: { data: StudioNodeData }) {
    return <RuleIcon className="studio-glyph" icon={<Mark data={data} />} />
}
