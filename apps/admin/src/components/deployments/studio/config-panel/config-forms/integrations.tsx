import { useState } from 'react'
import { Input } from '@everstack/ui/components'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import { useWorkflowActions, useWorkflows } from '@/hooks/deployments/use-workflows'
import { useStudioStore } from '@/stores/studio-store'
import { Choice, Fields, hint, MappedText, NumberField, Toggle } from '../fields'
import { isObject } from '../../testing/cases'
import type { FormProps } from './data-config'

function CallerNotice() {
    return <p className={hint}>Live calls use the caller’s workspace permissions. Background triggers without a signed-in identity or API key cannot run this step.</p>
}

export function WorkspaceForm({ config, onChange }: FormProps<'workspace'>) {
    const { data: actions = [], isLoading, error } = useWorkflowActions()
    const [query, setQuery] = useState('')
    const selected = actions.find((a) => a.id === config.action)
    const visible = actions.filter((a) => a.id === config.action || (a.category + ' ' + a.method).toLowerCase().includes(query.trim().toLowerCase()))
    const groups = [...new Set(visible.map((a) => a.category))]
    return <div className="space-y-3">
        <Input type="search" aria-label="Find a workspace action" value={query} onChange={(e) => setQuery(e.target.value)} placeholder="Search services and actions" className="h-8 text-[13px]" />
        <Choice label={'Action · ' + actions.length + ' available'} value={config.action}
            onChange={(action) => { if (action !== config.action) onChange({ ...config, action, arguments: {} }) }}>
            <option value="">{isLoading ? 'Loading actions…' : 'Choose an action'}</option>
            {config.action && !selected && <option value={config.action}>{config.action.split('/').pop()} (unavailable)</option>}
            {groups.map((group) => <optgroup label={group} key={group}>
                {visible.filter((a) => a.category === group).map((a) => <option key={a.id} value={a.id}>{a.category} · {a.method}</option>)}
            </optgroup>)}
        </Choice>
        {error && <p role="alert" className="text-xs text-danger">{error.message}</p>}
        {selected?.permission && <p className={hint}>Requires <code>{selected.permission}</code></p>}
        {config.action && <Fields key={config.action} label="Request fields" suggestions={selected?.inputs}
            value={config.arguments ?? {}} onChange={(args) => onChange({ ...config, arguments: args })} />}
        {selected && selected.outputs.length > 0 && <details>
            <summary className="cursor-pointer text-xs text-brand-main-200">Response fields</summary>
            {selected.outputs.map((field) => <div key={field.name} className="mt-1.5 flex items-center justify-between gap-2 text-xs">
                <code className="break-all text-brand-main-200">$prev.{field.name}</code>
                <span className="text-brand-main-400">{field.type}</span>
            </div>)}
        </details>}
        <CallerNotice />
    </div>
}

export function ToolForm({ config, onChange }: FormProps<'mcpTool'>) {
    const { data: servers = [], error: serverError, isLoading } = useMcpServers()
    const { data: tools = [], error, isLoading: loadingTools } = useFederatedTools()
    const [query, setQuery] = useState('')
    const available = tools.filter((t) => t.serverId === config.serverId)
    const selected = available.find((t) => t.name === config.toolName)
    const properties = selected?.inputSchema?.properties
    const fields = isObject(properties) ? Object.entries(properties).map(([name, spec]) => ({
        name, type: isObject(spec) && typeof spec.type === 'string' ? spec.type : 'any',
        choices: isObject(spec) && Array.isArray(spec.enum) ? spec.enum.filter((v): v is string => typeof v === 'string') : undefined,
    })) : []
    return <div className="space-y-3">
        <Choice label="MCP server" value={config.serverId} onChange={(serverId) => onChange({ ...config, serverId, toolName: '', arguments: {} })}>
            <option value="">{isLoading ? 'Loading servers…' : 'Choose a connected server'}</option>
            {servers.map((server) => <option key={server.id} disabled={!server.enabled} value={server.id}>{server.name}</option>)}
            {config.serverId && !servers.some((s) => s.id === config.serverId) && <option value={config.serverId}>{config.serverId} (unavailable)</option>}
        </Choice>
        {!isLoading && !servers.length && <p className={hint}>Register an MCP server in Gateway and discover its tools.</p>}
        {config.serverId && <>
            <Input type="search" className="h-8 text-[13px]" placeholder="Search tools" value={query} onChange={(e) => setQuery(e.target.value)} aria-label="Search tools" />
            <Choice label="Tool" value={config.toolName} onChange={(toolName) => onChange({ ...config, toolName, arguments: {} })}>
                <option value="">{loadingTools ? 'Loading tools…' : 'Choose a tool'}</option>
                {available.filter((t) => t === selected || t.name.toLowerCase().includes(query.trim().toLowerCase())).map((t) => <option key={t.name}>{t.name}</option>)}
                {config.toolName && !selected && <option value={config.toolName}>{config.toolName} (unavailable)</option>}
            </Choice>
            {selected && <p className={hint}>{selected.description}</p>}
            {!!config.toolName && <Fields key={config.serverId + config.toolName} label="Arguments" value={config.arguments ?? {}} suggestions={fields}
                onChange={(args) => onChange({ ...config, arguments: args })} />}
            {selected?.inputSchema && <details>
                <summary className="cursor-pointer text-xs text-brand-main-200">Tool schema</summary>
                <pre className="mt-2 max-h-56 overflow-auto text-xs text-brand-main-300">{JSON.stringify(selected.inputSchema, null, 2)}</pre>
            </details>}
        </>}
        {(error || serverError) && <p role="alert" className="text-xs text-danger">{(error ?? serverError)?.message}</p>}
        <CallerNotice />
    </div>
}

export function WorkflowPicker({ value, onChange }: { value: string; onChange: (workflowId: string, name?: string) => void }) {
    const current = useStudioStore((s) => s.workflowId)
    const { data = [], isLoading, error } = useWorkflows({ enabled: true, limit: 100 })
    const choices = data.filter((w) => w.id !== current && w.enabled)
    return <div className="space-y-3">
        <Choice label="Published workflow" value={value} onChange={(workflowId) => onChange(workflowId, choices.find((w) => w.id === workflowId)?.name)}>
            <option value="">{isLoading ? 'Loading…' : 'Choose a workflow'}</option>
            {choices.map((w) => <option key={w.id} value={w.id}>{w.name} · v{w.version}</option>)}
            {value && !choices.some((w) => w.id === value) && <option value={value}>{value}</option>}
        </Choice>
        {error && <p role="alert" className="text-xs text-danger">{error.message}</p>}
        {(data.length >= 100 || error) && <MappedText plain label="Workflow ID" value={value} onChange={(workflowId) => onChange(workflowId, choices.find((w) => w.id === workflowId)?.name)} />}
    </div>
}

export function ChildForm({ config, onChange }: FormProps<'subWorkflow'>) {
    return <div className="space-y-3">
        <WorkflowPicker value={config.workflowId} onChange={(workflowId) => onChange({ ...config, workflowId })} />
        <Toggle label="Run for each item" checked={config.forEach} onChange={(forEach) => onChange({ ...config, forEach })} />
        {config.forEach && <>
            <MappedText path label="Input list" value={config.source} onChange={(source) => onChange({ ...config, source })} />
            <NumberField label="Parallel runs" min={1} max={4} value={config.concurrency} onChange={(concurrency) => onChange({ ...config, concurrency })} />
        </>}
        <MappedText label="Child input" rows={3} item={config.forEach} value={config.input}
            placeholder={config.forEach ? '{{$item}}' : '{{$input}}'} onChange={(input) => onChange({ ...config, input })} />
        <p className={hint}>Calls the latest published version and waits for its result. {config.forEach
            ? 'Results keep input order in $prev.items. Use one parallel run for stateful or nested workflows.'
            : 'Read $prev.result for parsed JSON or $prev.content for text.'} A run can start 25 children across four levels.</p>
    </div>
}
