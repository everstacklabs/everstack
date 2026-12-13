import { nodeTone } from '../../canvas/node-appearance'
import { useId, useState } from 'react'
import { ArrowUpLeft, ChevronRight, Plus, Unplug } from 'lucide-react'
import { Button, Input } from '@everstack/ui/components'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { useCollections } from '@/hooks/deployments/use-memory'
import { useStudioStore } from '@/stores/studio-store'
import { cn } from '@/lib/utils'
import { NODE_REGISTRY } from '../../node-registry'
import { parseObject } from '../../testing/cases'
import { MAX_AGENT_ATTACHMENTS, owner, ports, resourceSummary } from '../../utils/agent-bindings'
import { agentUsesSkill } from '../../utils/skills'
import { workflowResources } from '../../utils/draft'
import { caption, Choice, hint, MappedText, NumberField, small, Toggle } from '../fields'
import type { FormProps } from './data-config'
import type { AutomationConfigs } from '../../types'
import { schemaFromExample } from '../../utils/agent-tools'

export function AgentConnections() {
    const id = useStudioStore((s) => s.selectedNodeId)
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const select = useStudioStore((s) => s.selectNode)
    const attach = useStudioStore((s) => s.connectResource)
    return <section aria-label="Agent connections" className="space-y-2">
        <div className={caption}>Connections</div>
        <p className={hint}>Choose a connection or drag an action onto the agent to give it a tool.</p>
        <div className="divide-y divide-[var(--es-edge)] rounded-lg border border-[var(--es-edge)]">
            {ports.map((port) => {
                const meta = NODE_REGISTRY[port.type]
                const links = edges.filter((e) => e.source === id && e.sourceHandle === port.id)
                const full = port.many && links.length >= MAX_AGENT_ATTACHMENTS
                return <div key={port.id} className="p-1">
                    <button type="button" disabled={full} onClick={() => id && attach(id, port.id)} className={cn(small, 'h-7 w-full justify-start')}>
                        <meta.Icon aria-hidden style={{ color: nodeTone(port.type) }} />{port.label}
                        {full ? <span className="ml-auto text-xs">Limit reached ({MAX_AGENT_ATTACHMENTS})</span> : links.length && !port.many ? <ChevronRight className="ml-auto" /> : <Plus className="ml-auto" />}
                    </button>
                    {links.map((e) => {
                        const n = nodes.find((item) => item.id === e.target)
                        return n && <button type="button" key={e.id} className="block w-full truncate rounded px-7 pb-1.5 text-left text-xs text-brand-main-300 hover:text-brand-main-50" onClick={() => select(n.id)}>
                            {resourceSummary(port.type, n.data.config)}
                        </button>
                    })}
                </div>
            })}
        </div>
    </section>
}

export function ResourceOwner({ id }: { id: string }) {
    const link = useStudioStore((s) => owner(id, s.edges))
    const agent = useStudioStore((s) => s.nodes.find((n) => n.id === link?.source))
    const disconnect = useStudioStore((s) => s.removeEdge)
    const select = useStudioStore((s) => s.selectNode)
    return link && agent ? <div className="flex items-center justify-between gap-2 px-3 py-2 es-rule-b">
        <button type="button" className={cn(small, 'min-w-0')} onClick={() => select(agent.id)}>
            <ArrowUpLeft aria-hidden /><span className="truncate">{agent.data.label}</span>
        </button>
        <button type="button" className={small} onClick={() => disconnect(link.id)}><Unplug aria-hidden />Disconnect</button>
    </div> : <p className={cn(hint, 'px-4 pt-3')}>Disconnected. Drag from a matching agent port to the diamond on this node to reconnect it.</p>
}

export function ModelForm({ config, onChange }: FormProps<'agentModel'>) {
    const options = useId()
    const { data = [], isLoading } = useGatewayModels()
    const fallback = useStudioStore((s) => owner(s.selectedNodeId ?? '', s.edges)?.sourceHandle === 'ai:fallback')
    return <div className="space-y-4">
        <label className="block space-y-1.5">
            <span className={caption}>{fallback ? 'Fallback model' : 'Chat model'}</span>
            <Input type="search" list={options} placeholder={isLoading ? 'Loading gateway models…' : 'Search or enter a model ID'} value={config.model}
                autoComplete="off" onChange={(e) => onChange({ ...config, model: e.target.value })} />
        </label>
        <datalist id={options}>{data.map((group) => group.models.map((model) => <option key={group.provider + ':' + model} value={model}>{group.provider}</option>))}</datalist>
        {fallback ? <>
            <NumberField label="Fallback attempts" value={config.attempts ?? 1} min={1} max={3} onChange={(attempts) => onChange({ ...config, attempts })} />
            <p className={hint}>The agent retries eligible model failures with this model. It keeps the conversation and tool results from the current turn.</p>
        </> : <>
            <p className={hint}>The gateway routes this model for the current workspace. It overrides the agent’s saved model in this workflow only.</p>
            <Toggle label="Override sampling" checked={config.temperature != null || config.maxTokens != null} onChange={(on) => onChange({ ...config, temperature: on ? 0.7 : undefined, maxTokens: on ? 4096 : undefined })} />
            {(config.temperature != null || config.maxTokens != null) && <>
                <NumberField label="Temperature" step={0.1} min={0} max={2} value={config.temperature ?? 0.7} onChange={(temperature) => onChange({ ...config, temperature })} />
                <NumberField label="Maximum tokens" min={1} max={1000000} value={config.maxTokens ?? 4096} onChange={(maxTokens) => onChange({ ...config, maxTokens })} />
            </>}
        </>}
    </div>
}

export function AgentMemoryForm({ config, onChange }: FormProps<'agentMemory'>) {
    return <div className="space-y-4">
        <Choice label="Memory source" value={config.mode} onChange={(mode) => onChange({ ...config, mode: mode as typeof config.mode })}>
            <option value="history">Conversation window</option>
            <option value="vector">Vector collection</option>
        </Choice>
        {config.mode === 'history' ? <>
            <NumberField label="Previous turns" min={1} max={50} value={config.turns} onChange={(turns) => onChange({ ...config, turns })} />
            <p className={hint}>Use the most recent turns in the supplied chat history. Requires inherited context. Independent test cases start fresh.</p>
        </> : <VectorMemory config={config} onChange={onChange} />}
    </div>
}

function VectorMemory({ config, onChange }: FormProps<'agentMemory'>) {
    const { data = [], isLoading } = useCollections()
    const list = useId()
    return <>
        <label className="block space-y-1.5">
            <span className={caption}>Collection</span>
            <Input list={list} value={config.collection} placeholder={isLoading ? 'Loading collections…' : 'Choose a collection'} onChange={(e) => onChange({ ...config, collection: e.target.value })} />
        </label>
        <datalist id={list}>{data.map((c) => <option key={c.id} value={c.name}>{c.documentCount} documents</option>)}</datalist>
        <NumberField label="Results" min={1} max={50} value={config.topK} onChange={(topK) => onChange({ ...config, topK })} />
        <NumberField label="Minimum score" min={0} max={1} step={0.05} value={config.minScore} onChange={(minScore) => onChange({ ...config, minScore })} />
        <Toggle label="Store replies in this collection" checked={config.storeResponses} onChange={(storeResponses) => onChange({ ...config, storeResponses })} />
        <p className={hint}>The agent searches with its mapped input. Live tests can read or write this collection.</p>
    </>
}

export function AgentSkillForm({ config, onChange }: FormProps<'agentSkill'>) {
    const skills = useStudioStore((s) => workflowResources(s.nodes)?.skills) ?? []
    const open = useStudioStore((s) => s.openResources)
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const id = useStudioStore((s) => s.selectedNodeId)
    const parent = id ? owner(id, edges)?.source : undefined
    const agent = nodes.find((n) => n.id === parent)
    const selected = skills.find((s) => s.name === config.name)
    return <div className="space-y-3">
        <Choice label="Workflow skill" value={config.name} onChange={(name) => onChange({ name })}>
            <option value="">Choose a skill</option>
            {skills.map((s) => {
                const used = agent && agentUsesSkill(agent, s.name, nodes, edges, id ?? undefined)
                return <option key={s.name} value={s.name} disabled={used}>{s.name}{used && ' · Already connected'}</option>
            })}
            {config.name && !selected && <option value={config.name}>{config.name} (missing)</option>}
        </Choice>
        {selected && <>
            <p className={hint}>{selected.description}</p>
            <pre className="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-lg bg-brand-main-900 p-3 text-xs leading-5 text-brand-main-200">{selected.content}</pre>
        </>}
        <button type="button" className={small} onClick={() => open('skills')}><Plus />Manage skills</button>
        <p className={hint}>Only the skill name and description go into the initial prompt. The agent can load the instructions with <code>use_skill</code>.</p>
    </div>
}

export function OutputForm({ config, onChange }: FormProps<'agentOutput'>) {
    const [example, setExample] = useState(false)
    const [draft, setDraft] = useState<string>()
    const [error, setError] = useState('')
    function save() {
        try {
            const schema: AutomationConfigs['agentOutput']['schema'] = example ? schemaFromExample(JSON.parse(draft ?? '')) : parseObject(draft ?? '')
            if (!['array', 'object'].includes(String(schema.type))) throw new Error('Use an object or array at the root')
            if (new TextEncoder().encode(JSON.stringify(schema)).length > 32768) throw new Error('The schema limit is 32 KiB')
            onChange({ schema })
            setExample(false)
            setDraft(undefined)
            setError('')
        } catch (err) { setError(err instanceof Error ? err.message : 'Invalid JSON') }
    }
    return <div className="space-y-3">
        <Choice label="Define output" value={example ? 'sample' : 'schema'} onChange={(v) => {
            setExample(v === 'sample')
            setDraft(v === 'sample' ? '' : undefined)
            setError('')
        }}>
            <option value="schema">JSON Schema</option>
            <option value="sample">Generate from an example</option>
        </Choice>
        <MappedText label={example ? 'Example JSON' : 'JSON Schema'} plain rows={13} value={draft ?? JSON.stringify(config.schema, null, 2)} onChange={setDraft} placeholder='{"priority":"high","score":0.8}' />
        {example && <p className={hint}>All sample keys become required. The first array item defines the item type. Only the generated schema is saved.</p>}
        {error && <p role="alert" className="text-xs text-danger">{error}</p>}
        {draft !== undefined && <div className="flex items-center gap-2">
            <Button size="sm" type="button" disabled={!draft.trim()} onClick={save}>{example ? 'Generate and apply' : 'Apply schema'}</Button>
            <span className={hint}>Unapplied changes</span>
        </div>}
        <p className={hint}>The agent receives the schema and validates its final answer before sending it downstream. Map <code>$prev.structured</code> or route invalid results through the agent’s error branch.</p>
    </div>
}
