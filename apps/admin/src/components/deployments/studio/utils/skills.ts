import { load, JSON_SCHEMA } from 'js-yaml'
import type { AgentConfig, AutomationConfigs, StudioNode, StudioEdge, WorkflowSkill } from '../types'
import { isObject } from '../testing/cases'

export function readSkillMarkdown(source: string): WorkflowSkill {
    const text = source.replace(/^\uFEFF/, '').replaceAll('\r\n', '\n')
    const front = /^---\n([\s\S]*?)\n---(?:\n|$)/.exec(text)
    const data = front ? load(front[1], { schema: JSON_SCHEMA }) : {}
    if (!isObject(data)) throw new Error('Invalid skill front matter')
    return {
        name: typeof data.name === 'string' ? data.name : '',
        description: typeof data.description === 'string' ? data.description : '',
        content: text.slice(front?.[0].length ?? 0).trim(),
    }
}

export function validateSkills(skills: WorkflowSkill[]) {
    if (skills.length > 32) return 'Use at most 32 skills in one workflow'
    const names = new Set<string>()
    const size = (s: string) => new TextEncoder().encode(s).length
    let total = 0
    for (const skill of skills) {
        if (!/^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$/.test(skill.name)) return 'Start the name with a letter or digit. Use up to 64 letters, digits, dots, hyphens or underscores.'
        if (names.has(skill.name)) return 'A skill with this name already exists'
        names.add(skill.name)
        if (!skill.content.trim()) return 'Add instructions before saving'
        if (size(skill.content) > 32768) return 'Instructions must fit within 32 KiB'
        if (size(skill.description) > 1024) return 'The description must fit within 1 KiB'
        total += size(skill.content)
    }
    if (total > 262144) return 'Combined instructions must fit within 256 KiB'
}

export function skillNames(value: unknown): string[] {
    if (!Array.isArray(value)) return []
    return value.filter(isObject).map((entry) => entry.name).filter((name): name is string => typeof name === 'string')
}


export function writeSkillMarkdown(skill: WorkflowSkill) {
    return ['---', 'name: ' + JSON.stringify(skill.name), 'description: ' + JSON.stringify(skill.description ?? ''), '---', '', skill.content.trim(), ''].join('\n')
}

// Agent nodes saved before connectors used skillNames. Honor those references
// alongside visible bindings until their owner explicitly disconnects them.
export function agentUsesSkill(agent: StudioNode, name: string, nodes: StudioNode[], edges: StudioEdge[], except?: string) {
    if (agent.data.nodeType !== 'agent' || !name) return false
    if ((agent.data.config as AgentConfig).skillNames?.includes(name)) return true
    return edges.some((e) => {
        if (e.source !== agent.id || e.sourceHandle !== 'ai:skill' || e.target === except) return false
        const target = nodes.find((n) => n.id === e.target)
        return target?.data.nodeType === 'agentSkill' && (target.data.config as AutomationConfigs['agentSkill']).name === name
    })
}

export function skillConsumers(name: string, nodes: StudioNode[], edges: StudioEdge[]) {
    return nodes.filter((n) => agentUsesSkill(n, name, nodes, edges) ||
        (n.data.nodeType === 'agentSkill' && (n.data.config as AutomationConfigs['agentSkill']).name === name &&
            !edges.some((e) => e.target === n.id && e.sourceHandle === 'ai:skill')))
}

export function renameSkillReferences(node: StudioNode, from: string, to: string): StudioNode {
    const { data } = node
    if (data.nodeType === 'agent') {
        const agent = data.config as AgentConfig
        if (agent.skillNames?.includes(from)) {
            const skillNames = [...new Set(agent.skillNames.map((n) => n === from ? to : n))]
            return { ...node, data: { ...data, config: { ...agent, skillNames } } }
        }
    }
    if (data.nodeType === 'agentSkill' && (data.config as AutomationConfigs['agentSkill']).name === from) {
        return { ...node, data: { ...data, label: data.label === from ? to : data.label, config: { name: to } } }
    }
    return node
}
