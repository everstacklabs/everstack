import { DEFAULT_NODE_DESIGN } from '../utils/node-geometry'
import { createContext } from 'react'
import { NODE_REGISTRY } from '../node-registry'
import type { NodeDesign, StudioNodeData, StudioNodeType } from '../types'

export const DesignContext = createContext<NodeDesign>(DEFAULT_NODE_DESIGN)

// Keep the same icon accents in the palette, canvas, inspector and tests.
// Reserve solid outlines and checkmarks for actual execution state.
export function nodeTone(type: StudioNodeType) {
    switch (type) {
        case 'start':
        case 'agentSkill':
        case 'setFields':
        case 'response': return 'var(--es-ok)'
        case 'agent':
        case 'provider':
        case 'agentMemory': return 'var(--es-info)'
        case 'agentTool':
        case 'httpRequest':
        case 'function': return 'var(--es-warn)'
        case 'stop':
        case 'agentOutput': return 'var(--es-bad)'
        default: return 'color-mix(in oklab, ' + (NODE_REGISTRY[type]?.color || 'var(--es-info)') + ' 62%, var(--color-brand-main-50))'
    }
}

const word = (v: unknown) => typeof v === 'string' ? v : ''
const humanize = (v: unknown) => word(v).replace(/_/g, ' ').replace(/([a-z])([A-Z])/g, '$1 $2').replace(/^./, (c) => c.toUpperCase())
const count = (n: number, label: string) => n + ' ' + label + (n === 1 ? '' : 's')

// Keep prompts, templates, credentials and values off the canvas. Use the
// operation and shape of the data to distinguish similarly named steps.
export function nodeHint({ nodeType, config }: StudioNodeData): string {
    const c = config as unknown as Record<string, unknown>
    switch (nodeType) {
        case 'start': {
            const vars = Object.keys(c.variables ?? {}).length
            return vars ? count(vars, 'variable') : c.inputTemplate ? 'Mapped input' : 'Workflow input'
        }
        case 'auth':
            return ({ api_key: 'API key', jwt: 'JWT', webhook: 'Webhook', none: 'None' })[word(c.mode)] || 'Authentication'
        case 'rateLimiter': return 'Provider limits'
        case 'cache': return humanize(c.type) + ' · ' + (Number(c.ttl) || 3600) + 's'
        case 'router': return count(Array.isArray(c.mappings) ? c.mappings.length : 0, 'route')
        case 'provider': return word(c.model) || humanize(c.providerType) || 'Choose a model'
        case 'function': return word(c.functionName) || 'Choose a function'
        case 'loadBalancer': return humanize(c.strategy)
        case 'inputGuardrails':
        case 'outputGuardrails':
            return count(Object.values(c).filter((v) => v === true).length, 'check')
        case 'httpRequest':
        case 'webhook': {
            const method = word(c.method) || (nodeType === 'webhook' ? 'POST' : 'GET')
            if (typeof c.url === 'string' && /^https?:\/\//i.test(c.url)) {
                try {
                    const host = new URL(c.url).hostname
                    if (!host.includes('{')) return method + ' · ' + host
                } catch { /* The user may still be typing. */ }
            }
            return method + ' request'
        }
        case 'ifElse': return c.conditionType === 'compare' ? humanize(c.operator) : humanize(c.conditionType)
        case 'memory': return [humanize(c.operation), word(c.collection)].filter(Boolean).join(' · ')
        case 'state': return [humanize(c.operation), word(c.key)].filter(Boolean).join(' · ')
        case 'notify': return c.target === 'webhook' ? 'Webhook' : word(c.channelRef) || 'Channel'
        case 'items':
        case 'merge': return [humanize(c.operation), word(c.field)].filter(Boolean).join(' · ')
        case 'setFields': {
            const fields = Object.keys(c.fields ?? {})
            return fields.length > 3 ? count(fields.length, 'field') : fields.join(', ') || 'Map fields'
        }
        case 'switch': return count(Array.isArray(c.cases) ? c.cases.length : 0, 'rule') + ' + fallback'
        case 'workspace': return humanize(word(c.action).split('/').pop()) || 'Choose an action'
        case 'mcpTool': return word(c.toolName) || 'Choose a tool'
        case 'subWorkflow': return c.workflowId ? c.forEach ? 'For each item' : 'Single run' : 'Choose a workflow'
        case 'wait': return count(Number(c.seconds) || 0, 'second')
        case 'stop': return 'Fail this run'
        case 'tts':
        case 'stt':
        case 'voiceClone': return word(c.model) || humanize(c.provider) || 'Choose a model'
        case 'response': return c.template ? 'Mapped response' : c.streaming ? 'Streaming' : humanize(c.format) || 'Batch'
        default: return ''
    }
}
