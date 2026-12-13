import { replayBlock } from '@/lib/replay-privacy'
import { useStudioStore } from '@/stores/studio-store'
import { Plus, Sparkles, Trash2 } from 'lucide-react'
import { Input } from '@everstack/ui/components'
import type { JsonObject } from '@everstack/client'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useWorkflowActions } from '@/hooks/deployments/use-workflows'
import { useFederatedTools } from '@/hooks/gateway/use-mcp'
import { cn } from '@/lib/utils'
import { isObject, validKey } from '../../testing/cases'
import { fieldType, fieldTypes, toolAlias, toolDestination, toolIssues, taskInput, toolFromPalette } from '../../utils/agent-tools'
import type { AutomationConfigs, FunctionConfig, HttpRequestConfig, ModelField, ToolKind } from '../../types'
import { caption, Choice, Fields, hint, MappedText, NumberField, small, Toggle } from '../fields'
import type { FormProps } from './data-config'
import { WorkflowPicker, ToolForm, WorkspaceForm } from './integrations'
import { FunctionConfigForm } from './function-config'
import { RequestFields } from './http-request-config'

function ModelInput({ value, onChange, remove }: { value: ModelField; onChange: (v: ModelField) => void; remove: () => void }) {
    return <div className="space-y-2 rounded-lg border border-[var(--es-edge)] p-2.5">
        <div className="flex items-end gap-1">
            <label className="min-w-0 flex-1 space-y-1.5">
                <span className={caption}>Field name</span>
                <Input className="h-8 font-mono text-xs" value={value.name} placeholder="query" onChange={(e) => onChange({ ...value, name: e.target.value })} />
            </label>
            <Choice label="Type" value={value.type} onChange={(type) => onChange({ ...value, type: type as ModelField['type'] })}>
                {fieldTypes.map((t) => <option key={t}>{t}</option>)}
            </Choice>
            <QuietIconButton {...replayBlock} label={'Remove model input ' + value.name} icon={<Trash2 className="size-3.5" />} onClick={remove} />
        </div>
        <MappedText label="Instructions for the model" plain rows={2} value={value.description} placeholder="What should the model supply?"
            onChange={(description) => onChange({ ...value, description })} />
        <Toggle label="Required" checked={value.required} onChange={(required) => onChange({ ...value, required })} />
    </div>
}

function SavedAgent({ value, onChange }: { value: string; onChange: (id: string, name: string, description?: string) => void }) {
    const { data: agents = [], isLoading, error } = useAgents({ enabled: true })
    const current = useStudioStore((s) => {
        const parent = s.edges.find((e) => e.target === s.selectedNodeId)?.source
        const cfg = s.nodes.find((n) => n.id === parent)?.data.config
        return cfg && 'agentId' in cfg && !('useInline' in cfg && cfg.useInline) ? cfg.agentId : undefined
    })
    return <>
        <Choice label="Saved agent" value={value} onChange={(id) => {
            const selected = agents.find((agent) => agent.id === id)
            onChange(id, selected?.name ?? '', selected?.description)
        }}>
            <option value="">{isLoading ? 'Loading agents…' : 'Choose a specialist'}</option>
            {agents.map((agent) => <option key={agent.id} value={agent.id} disabled={agent.id === current}>{agent.name}</option>)}
            {value && !agents.some((a) => a.id === value) && <option value={value}>{value} (unavailable)</option>}
        </Choice>
        {error && <p role="alert" className="text-xs text-danger">{error.message}</p>}
    </>
}

export function AgentToolForm({ config, onChange }: FormProps<'agentTool'>) {
    const { kind, inputs = [], settings = {} } = config
    const { data: actions = [] } = useWorkflowActions(kind === 'workspace')
    const { data: tools = [] } = useFederatedTools(undefined, kind === 'mcpTool')
    const action = actions.find((a) => a.id === settings.action)
    const schema = tools.find((t) => t.serverId === settings.serverId && t.name === settings.toolName)?.inputSchema
    const fields: ModelField[] = kind === 'workspace' ? (action?.inputs ?? []).map((field) => ({
        name: field.name, type: fieldType(field.type), required: true,
        description: field.choices?.length ? 'Choose from ' + field.choices.join(', ') : '',
    })) : kind === 'mcpTool' && isObject(schema?.properties) ? Object.entries(schema.properties).map(([name, spec]) => ({
        name, type: fieldType(isObject(spec) ? String(spec.type) : 'string'),
        description: isObject(spec) && typeof spec.description === 'string' ? spec.description.slice(0, 512) : '',
        required: Array.isArray(schema.required) && schema.required.includes(name),
    })) : []
    const destination = toolDestination(config)
    const fixed = settings[destination]
    const available = fields.filter((f) => validKey(f.name) && !inputs.some((item) => item.name === f.name) && !(isObject(fixed) && Object.hasOwn(fixed, f.name)))
    const issues = toolIssues(config)
    function update(next: object, title?: string, help?: string) {
        const change = title !== undefined
        onChange({
            ...config, settings: next as JsonObject,
            ...(change ? { name: toolAlias(title), description: help ?? title, inputs: [] } : {}),
        })
    }
    function add(field: ModelField) { onChange({ ...config, inputs: [...inputs, field] }) }
    return <div className="space-y-4">
        <Choice label="Tool source" value={kind} onChange={(value) => {
            const kind = value as ToolKind
            onChange(toolFromPalette(kind, undefined, []))
        }}>
            <option value="workspace">Everstack action</option>
            <option value="mcpTool">MCP tool</option>
            <option value="function">Function</option>
            <option value="agent">Saved agent</option>
            <option value="subWorkflow">Published workflow</option>
            <option value="httpRequest">HTTP request</option>
        </Choice>
        {kind === 'workspace' && <WorkspaceForm config={settings as AutomationConfigs['workspace']} onChange={(next) => {
            const selected = actions.find((a) => a.id === next.action)
            update(next, next.action !== settings.action ? selected?.method ?? '' : undefined,
                selected && (selected.category + ' · ' + selected.method.replace(/([a-z])([A-Z])/g, '$1 $2')))
        }} />}
        {kind === 'mcpTool' && <ToolForm config={settings as AutomationConfigs['mcpTool']} onChange={(next) => {
            const selected = tools.find((t) => t.serverId === next.serverId && t.name === next.toolName)
            update(next, next.toolName !== settings.toolName ? next.toolName : undefined, selected?.description?.slice(0, 1024))
        }} />}
        {kind === 'function' && <FunctionConfigForm tool config={settings as unknown as FunctionConfig}
            onChange={(next) => update(next, next.functionId !== settings.functionId ? next.functionName : undefined)} />}
        {kind === 'agent' && <>
            <SavedAgent value={String(settings.agentId ?? '')} onChange={(agentId, title, help) => onChange({
                ...config, name: toolAlias(title), description: (help || title).slice(0, 1024), inputs: [taskInput()], settings: { agentId, arguments: {} },
            })} />
            <Fields label="Fixed inputs" value={isObject(fixed) ? fixed : {}} onChange={(args) => update({ ...settings, arguments: args })} />
            <p className={hint}>The saved agent starts a fresh conversation with its own model, skills and tools. A single text field named input becomes the task. Multiple fields arrive as JSON.</p>
        </>}
        {kind === 'subWorkflow' && <>
            <WorkflowPicker value={String(settings.workflowId ?? '')} onChange={(workflowId, title) => update({ workflowId, arguments: {} }, title ?? '')} />
            <Fields label="Fixed inputs" value={isObject(fixed) ? fixed : {}} onChange={(args) => update({ ...settings, arguments: args })} />
            <p className={hint}>Each call sends an object to the published workflow as <code>$input</code> and waits for a reply.</p>
        </>}
        {kind === 'httpRequest' && <RequestFields tool config={settings as unknown as HttpRequestConfig} onChange={(next) => update(next)} />}
        <Toggle label="Limit calls per run" checked={config.maxCalls != null} onChange={(on) => onChange({ ...config, maxCalls: on ? 1 : undefined })} />
        {config.maxCalls != null && <NumberField label="Maximum calls" min={1} max={100} value={config.maxCalls} onChange={(maxCalls) => onChange({ ...config, maxCalls })} />}
        <section className="space-y-3 border-t border-[var(--es-edge)] pt-4">
            <h3 className="text-[13px] font-medium text-brand-main-50">What the agent sees</h3>
            <MappedText label="Tool name" value={config.name} plain placeholder="find_order" onChange={(name) => onChange({ ...config, name })} />
            <MappedText label="When to call this tool" value={config.description} plain rows={3} placeholder="Find a single order by its reference number."
                onChange={(description) => onChange({ ...config, description })} />
            <div className="flex items-center justify-between gap-2">
                <span className={cn(caption, 'flex items-center gap-1.5')}><Sparkles className="size-3.5 text-info" />Model inputs</span>
                <button type="button" className={small} disabled={inputs.length >= 64}
                    onClick={() => add({ name: '', type: 'string', description: '', required: true })}><Plus aria-hidden />Add input</button>
            </div>
            <p className={hint}>The model can supply only these {destination === 'query' ? 'query parameters' : destination === 'jsonBody' ? 'body fields' : 'arguments'}.
                {' '}Keep account IDs, credentials and limits fixed above. The model receives the tool’s result.</p>
            {!!available.length && <div className="flex max-h-36 flex-wrap gap-1 overflow-y-auto">
                {available.map((field) => <button type="button" key={field.name} disabled={inputs.length >= 64}
                    className={cn(small, 'min-w-0 border border-[var(--es-edge)]')} onClick={() => add(field)}>
                    <Plus aria-hidden /><span className="sr-only">Let model fill </span><span className="truncate">{field.name}</span><span aria-hidden className="text-brand-main-400">{field.type}</span>
                </button>)}
            </div>}
            {inputs.map((field, i) => <ModelInput key={i} value={field} onChange={(v) => onChange({ ...config, inputs: inputs.map((f, j) => i === j ? v : f) })}
                remove={() => onChange({ ...config, inputs: inputs.filter((_, j) => i !== j) })} />)}
            {!!issues.length && <ul className="space-y-1 text-xs text-warning">{issues.map((issue) => <li key={issue}>{issue}</li>)}</ul>}
            {!issues.length && <code className="block break-all text-xs text-brand-main-300">wf_{config.name}({inputs.map((f) => f.name + (f.required ? '' : '?')).join(', ')})</code>}
        </section>
    </div>
}
