import { useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ChevronRight, Clock3, Plus, RefreshCw, Webhook, Zap } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { CreateTriggerDialog } from '@/components/deployments/agents/create-trigger-dialog'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useWorkflowTriggers, useTriggerExecutions, useUpdateTrigger } from '@/hooks/deployments/use-agent-triggers'
import { useAgents } from '@/hooks/deployments/use-agents'
import type { AgentTrigger } from '@/server/agent-triggers'
import { useExecutionStore } from '@/stores/execution-store'
import { MAX_CASES } from '../testing/cases'
import { useStudioStore } from '@/stores/studio-store'
import { cn } from '@/lib/utils'
import { describeTriggerSchedule } from '../utils/trigger-summary'
import { credentialKeys } from '../utils/request-auth'
import { hint, small } from '../config-panel/fields'

function Activity({ id }: { id: string }) {
    const { data, isLoading, error, refetch, isFetching } = useTriggerExecutions(id, 5)
    const canAdd = useExecutionStore((s) => !s.isExecuting && s.suite.length < MAX_CASES)
    const caseFromRun = useExecutionStore((s) => s.caseFromRun)
    return <div>
        <div className="flex items-center justify-between">
            <h4 className="text-xs font-medium text-brand-main-200">Recent trigger runs</h4>
            <QuietIconButton label="Refresh trigger runs" disabled={isFetching}
                icon={<RefreshCw className="size-3.5" />} onClick={() => void refetch()} />
        </div>
        {error ? <p role="alert" className="break-words text-xs text-danger">{error.message}</p>
            : isLoading ? <p className={hint}>Loading runs…</p>
            : !data?.executions.length ? <p className={hint}>No runs yet.</p>
            : data.executions.map((run) => <div key={run.id} className="mt-1 text-xs">
                <div className="flex flex-wrap justify-between gap-x-2 text-brand-main-300">
                    <span>{formatTimestamp(run.startedAt)}</span>
                    <span className="capitalize">{run.status} · {run.durationMs} ms</span>
                </div>
                {run.errorMessage && <p className="break-words text-danger">{run.errorMessage}</p>}
                {run.inputRendered && <button type="button" className={small} disabled={!canAdd}
                    onClick={() => caseFromRun(run.inputRendered)}>Copy input to isolated test</button>}
            </div>)}
    </div>
}

function TriggerRow({ trigger, owner, published }: { trigger: AgentTrigger; owner?: string; published: boolean }) {
    const [expanded, setExpanded] = useState(false)
    const [resume, setResume] = useState(false)
    const update = useUpdateTrigger()
    const Icon = trigger.triggerType === 'cron' ? Clock3 : trigger.triggerType === 'webhook' ? Webhook : Zap
    const circuitOpen = trigger.circuitState === 'open'
    const active = trigger.enabled && published && !circuitOpen
    const status = !trigger.enabled ? 'Paused' : !published ? 'Needs publication' : circuitOpen ? 'Circuit open' : 'Active'
    const change = () => update.mutate({ id: trigger.id, enabled: !trigger.enabled }, {
        onSuccess: () => setResume(false),
    })

    return <div className="es-rule-b px-4">
        <button className="flex w-full items-center gap-2.5 py-3 text-left hover:text-brand-main-50" type="button"
            aria-expanded={expanded} onClick={() => { setExpanded(!expanded); setResume(false) }}>
            <Icon aria-hidden className="size-4 shrink-0 text-brand-main-300" />
            <span className="min-w-0 flex-1">
                <span className="block truncate text-[13px] font-medium text-brand-main-100">{trigger.name}</span>
                <span className="mt-0.5 block truncate text-xs text-brand-main-400">{describeTriggerSchedule(trigger)}</span>
            </span>
            <span className={cn('text-xs', active ? 'text-success' : 'text-brand-main-400')}>{status}</span>
            <ChevronRight aria-hidden className={cn('size-3.5 shrink-0 text-brand-main-400', expanded && 'rotate-90')} />
        </button>
        {expanded && <div className="space-y-3 pb-4">
            <div className="flex flex-wrap items-center justify-between gap-2">
                <Link to="/deployments/agents/$agentId/automations" params={{ agentId: trigger.agentId }}
                    className="min-w-0 truncate text-xs text-brand-main-200 underline underline-offset-2">
                    {owner || 'Agent'} automations
                </Link>
                {(trigger.enabled || published) && !resume && <button type="button" disabled={update.isPending}
                    className={small} onClick={() => trigger.enabled ? change() : setResume(true)}>
                    {trigger.enabled ? 'Pause trigger' : 'Resume trigger'}
                </button>}
            </div>
            {resume && published && !trigger.enabled && <div className="space-y-1.5">
                <p className={hint}>Resuming allows this trigger to run the published workflow with live integrations.</p>
                <Button size="sm" variant="outline" disabled={update.isPending} onClick={change}>Confirm resume</Button>
                <button type="button" disabled={update.isPending} className={small} onClick={() => setResume(false)}>Cancel</button>
            </div>}
            {update.error && <p className="break-words text-xs text-danger" role="alert">{update.error.message}</p>}
            <Activity id={trigger.id} />
        </div>}
    </div>
}

export function WorkflowTriggers() {
    const workflowId = useStudioStore((s) => s.workflowId)
    const name = useStudioStore((s) => s.publishedSnapshot?.name ?? s.name)
    const version = useStudioStore((s) => s.publishedSnapshot?.version ?? s.version)
    const published = useStudioStore((s) => s.enabled || !!s.publishedSnapshot)
    const steps = useStudioStore((s) => s.publishedSnapshot?.nodes ?? s.nodes)
    const { data: triggers = [], isLoading, error, refetch } = useWorkflowTriggers(workflowId)
    const { data: agents = [] } = useAgents()
    const [creating, setCreating] = useState(false)
    const needsCaller = published && (credentialKeys(steps).length > 0 || steps.some(({ data }) =>
        ['mcpTool', 'workspace'].includes(data.nodeType)
        || (data.nodeType === 'agentTool' && ['mcpTool', 'workspace'].includes(String((data.config as { kind?: string }).kind)))))

    return <div className="min-h-0 overflow-y-auto">
        <div className="es-rule-b space-y-2 px-4 py-3">
            <div className="flex items-center justify-between gap-2">
                <span className="text-[13px] font-medium text-brand-main-100">{published ? 'Published v' + version : 'Draft'}</span>
                <Button variant="outline" size="sm" disabled={!workflowId || !published || !!error}
                    onClick={() => setCreating(true)}><Plus aria-hidden className="size-3.5" />Add trigger</Button>
            </div>
            <p className={hint}>{published ? 'Triggers use the latest published version. Calls are live and ignore test pins.'
                : 'Publish this workflow to create or resume a trigger.'}</p>
            {needsCaller && <p className="text-xs leading-relaxed text-warning">Triggers run without a signed-in caller or test headers. Paths using workspace actions, MCP tools or credentials from request metadata can fail.</p>}
        </div>
        {isLoading ? <p className={cn(hint, 'p-4')}>Loading triggers…</p>
            : error ? <div className="space-y-2 p-4">
                <p role="alert" className="break-words text-xs text-danger">{error.message}</p>
                <button type="button" className={small} onClick={() => void refetch()}>Try again</button>
            </div>
            : !triggers.length ? <ListEmpty compact icon={Zap} title="No triggers">Run on a schedule, receive a webhook or respond to an agent event.</ListEmpty>
            : triggers.map((trigger) => <TriggerRow key={trigger.id} trigger={trigger} published={published}
                owner={agents.find((a) => a.id === trigger.agentId)?.name} />)}
        {creating && workflowId && published && <CreateTriggerDialog key={workflowId} open onOpenChange={setCreating}
            workflow={{ id: workflowId, name, version }} />}
    </div>
}
