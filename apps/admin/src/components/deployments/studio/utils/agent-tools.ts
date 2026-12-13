import { requestIssues } from './request-auth'
import { isObject, validKey } from '../testing/cases'
import { actionLabel, initialNodeData, type ActionPreset } from './action-presets'
import type { JsonObject } from '@everstack/client'
import type { AutomationConfigs, ModelField, StudioNodeType, ToolKind } from '../types'

export type AgentTool = AutomationConfigs['agentTool']
export const fieldTypes: ModelField['type'][] = ['string', 'integer', 'number', 'boolean', 'object', 'array']

export function fieldType(type: string): ModelField['type'] {
    if (fieldTypes.includes(type as ModelField['type'])) return type as ModelField['type']
    if (type.endsWith('[]')) return 'array'
    if (/^(s?fixed|s?int|uint)(32|64)$/.test(type)) return 'integer'
    if (type === 'bool') return 'boolean'
    if (type === 'double' || type === 'float') return 'number'
    if (type === 'message' || type.startsWith('map')) return 'object'
    return 'string'
}

export function toolAlias(source: string) {
    return source.replace(/([a-z0-9])([A-Z])/g, '$1_$2').toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^[^a-z]+/, '').slice(0, 60).replace(/_+$/, '')
}

export function toolDestination({ kind, settings }: AgentTool) {
    if (kind === 'function') return 'parameterMappings'
    if (kind === 'httpRequest') return ['GET', 'HEAD'].includes(String(settings.method || 'GET').toUpperCase()) ? 'query' : 'jsonBody'
    return 'arguments'
}

export function toolIssues(config: AgentTool) {
    const { kind, name, description, inputs, settings } = config
    const problems: string[] = []
    if (!/^[a-zA-Z][a-zA-Z0-9_-]{0,59}$/.test(name?.trim() ?? '')) problems.push('Use up to 60 letters, numbers, _ or - for the tool name. Start with a letter.')
    if (!description?.trim() || new TextEncoder().encode(description).length > 2048) problems.push('Describe when to call this tool in up to 2048 bytes.')
    if (!isObject(settings)) return [...problems, 'Configure the tool destination.']
    switch (kind) {
        case 'agent': if (!settings.agentId) problems.push('Choose a saved agent.'); break
        case 'workspace': if (!settings.action) problems.push('Select an Everstack action.'); break
        case 'function': if (!settings.functionId) problems.push('Choose a function.'); break
        case 'mcpTool': if (!settings.serverId || !settings.toolName) problems.push('Choose a connected MCP tool.'); break
        case 'subWorkflow': if (!settings.workflowId) problems.push('Choose a published workflow.'); break
        case 'httpRequest':
            problems.push(...requestIssues(settings, true))
            if (toolDestination(config) === 'jsonBody' && !['json', 'form'].includes(String(settings.bodyMode))) problems.push('Choose JSON or form fields for the request body.')
            break
        default: problems.push('Choose a supported tool.')
    }
    if (config.maxCalls != null && (!Number.isInteger(config.maxCalls) || config.maxCalls < 1 || config.maxCalls > 100)) problems.push('Choose a call limit from 1 to 100.')
    const fixed = settings[toolDestination(config)]
    if (kind === 'agent' && !inputs?.length && (!isObject(fixed) || !Object.keys(fixed).length)) problems.push('Provide an input for the agent task.')
    const names = new Set<string>()
    if (!Array.isArray(inputs) || inputs.length > 64) return [...problems, 'Choose up to 64 model inputs.']
    let query: URLSearchParams | undefined
    if (kind === 'httpRequest' && toolDestination(config) === 'query') {
        try { query = new URL(String(settings.url)).searchParams } catch { /* URL reported above */ }
    }
    for (const field of inputs) {
        if (query && (query.has(field.name) || (isObject(settings.pagination) && settings.pagination.parameter === field.name))) {
            problems.push(field.name + ' is already set by the URL or pagination.')
        }
        if (!validKey(field.name) || names.has(field.name)) problems.push('Use a unique name for each model input, starting with a letter.')
        if (isObject(fixed) && Object.hasOwn(fixed, field.name)) problems.push(field.name + ' already has a fixed value. Remove one mapping.')
        if (!fieldTypes.includes(field.type)) problems.push('Choose a type for ' + field.name + '.')
        if (new TextEncoder().encode(field.description).length > 1024) problems.push('Shorten the description for ' + field.name + '.')
        names.add(field.name)
    }
    return [...new Set(problems)]
}


export const agentToolKind = (type: StudioNodeType): type is ToolKind =>
    ['agent', 'function', 'mcpTool', 'workspace', 'subWorkflow', 'httpRequest'].includes(type)

// The palette and a drop on the canvas use exactly the same constructor.
// Automatic naming is deterministic, even when using one action twice.
export function toolFromPalette(kind: ToolKind, preset: ActionPreset | undefined, aliases: string[]): AgentTool {
    const data = initialNodeData(kind, preset)
    const name = kind === 'workspace' && preset?.type === kind ? actionLabel(preset.action)
        : kind === 'mcpTool' && preset?.type === kind ? preset.toolName : ''
    const base = toolAlias(name)
    let alias = base
    for (let i = 2; base && aliases.includes(alias); i++) alias = base.slice(0, 56) + '_' + i
    return {
        kind, name: alias, description: name.slice(0, 512), inputs: kind === 'agent' ? [taskInput()] : [],
        maxCalls: kind === 'agent' ? 1 : undefined,
        settings: kind === 'agent' ? { agentId: '', arguments: {} } : kind === 'subWorkflow' ? { workflowId: '', arguments: {} } : data.config as JsonObject,
    }
}

export function taskInput(): ModelField {
    return { name: 'input', type: 'string', description: 'Self-contained task with all necessary context', required: true }
}

export function schemaFromExample(value: unknown): JsonObject {
    if (isObject(value)) return { type: 'object', properties: Object.fromEntries(Object.entries(value).map(([k, v]) => [k, schemaFromExample(v)])), required: Object.keys(value), additionalProperties: false }
    if (Array.isArray(value)) return { type: 'array', items: value.length ? schemaFromExample(value[0]) : {} }
    return { type: value === null ? 'null' : typeof value }
}
