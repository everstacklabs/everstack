import { replayBlock } from '@/lib/replay-privacy'
import { useId, useState } from 'react'
import { SelectionCard } from '@/components/common/selection-card'
import { useCreateTrigger } from '@/hooks/deployments/use-agent-triggers'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { ui } from '@everstack/ui'

const { Dialog, DialogContent, DialogHeader, DialogTitle, DialogDescription, DialogFooter, Button, Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Textarea } = ui

const NO_WORKFLOW = '__agent__'

type Props = (
    | { agentId: string; workflow?: never }
    | { agentId?: never; workflow: { id: string; name: string; version: number } }
) & {
    open: boolean
    onOpenChange: (open: boolean) => void
}

export function CreateTriggerDialog({ agentId: fixedAgentId, workflow, open, onOpenChange }: Props) {
    const prefix = useId()
    const [owner, setOwner] = useState('')
    const agentId = fixedAgentId ?? owner
    const createTrigger = useCreateTrigger()
    const { data: agents = [], isLoading: loadingAgents, error: agentsError } = useAgents()
    const { data: workflows = [] } = useWorkflows({}, !workflow && open)
    const [step, setStep] = useState<'type' | 'config' | 'limits'>('type')
    const [triggerType, setTriggerType] = useState<string>('')
    const [name, setName] = useState('')
    const [cronExpression, setCronExpression] = useState('')
    const [cronTimezone, setCronTimezone] = useState('UTC')
    const [eventSourceAgentId, setEventSourceAgentId] = useState('')
    const [eventType, setEventType] = useState('session.end')
    const [inputTemplate, setInputTemplate] = useState('')
    const [chosenWorkflowId, setWorkflowId] = useState('')
    const workflowId = workflow?.id ?? chosenWorkflowId
    const [maxRetries, setMaxRetries] = useState(0)
    const [timeoutSeconds, setTimeoutSeconds] = useState(300)
    const [maxConcurrent, setMaxConcurrent] = useState(1)

    const [webhookResult, setWebhookResult] = useState<{ secret: string; url: string } | null>(null)

    const resetForm = () => {
        createTrigger.reset()
        setOwner('')
        setStep('type')
        setTriggerType('')
        setName('')
        setCronExpression('')
        setCronTimezone('UTC')
        setEventSourceAgentId('')
        setEventType('session.end')
        setInputTemplate('')
        setWorkflowId('')
        setMaxRetries(0)
        setTimeoutSeconds(300)
        setMaxConcurrent(1)
        setWebhookResult(null)
    }

    const limitsValid = Number.isInteger(maxRetries) && maxRetries >= 0 && maxRetries <= 10
        && Number.isInteger(timeoutSeconds) && timeoutSeconds >= 30 && timeoutSeconds <= 3600
        && Number.isInteger(maxConcurrent) && maxConcurrent >= 1 && maxConcurrent <= 50
    const handleCreate = () => {
        if (!agentId || !configurationComplete || !limitsValid || createTrigger.isPending) return
        createTrigger.mutate({
            agentId,
            name: name.trim(),
            triggerType,
            cronExpression: triggerType === 'cron' ? cronExpression.trim() : undefined,
            cronTimezone: triggerType === 'cron' ? cronTimezone.trim() : undefined,
            eventSourceAgentId: triggerType === 'event' ? eventSourceAgentId : undefined,
            eventType: triggerType === 'event' ? eventType : undefined,
            inputTemplate: inputTemplate || undefined,
            workflowId: workflowId || undefined,
            maxRetries,
            timeoutSeconds,
            maxConcurrent,
        }, {
            onSuccess: (result) => {
                // Do not keep the one-time signing secret in mutation state.
                if (triggerType === 'webhook' && result.webhookSecret) {
                    setWebhookResult({ secret: result.webhookSecret, url: result.webhookUrl })
                    createTrigger.reset()
                } else {
                    resetForm()
                    onOpenChange(false)
                }
            },
        })
    }

    const handleClose = () => {
        if (createTrigger.isPending) return
        resetForm()
        onOpenChange(false)
    }

    const configurationComplete =
        triggerType === 'cron'
            ? cronExpression.trim().split(/\s+/).length === 5 && cronTimezone.trim().length > 0
            : triggerType === 'event'
              ? eventSourceAgentId.length > 0 && eventSourceAgentId !== agentId && eventType.length > 0
              : triggerType === 'webhook'

    return (
        <Dialog open={open} onOpenChange={handleClose}>
            <DialogContent className="max-h-[90dvh] max-w-lg overflow-y-auto">
                <DialogHeader>
                    <DialogTitle>Create Trigger</DialogTitle>
                    <DialogDescription>
                        {webhookResult
                            ? 'Webhook created. Save the secret now.'
                            : workflow ? <>Runs the published version of <strong className="break-all font-medium">{workflow.name}</strong>. The owning agent manages this trigger.</>
                            : 'Configure an automated trigger for this agent.'}
                    </DialogDescription>
                </DialogHeader>

                {webhookResult ? (
                    <div className="space-y-4" {...replayBlock}>
                        <div className="space-y-2">
                            <Label htmlFor={prefix + '-url'}>Webhook URL</Label>
                            <Input id={prefix + '-url'} readOnly value={webhookResult.url} className="font-mono text-xs" />
                        </div>
                        <div className="space-y-2">
                            <Label htmlFor={prefix + '-secret'}>Webhook Secret</Label>
                            <Input id={prefix + '-secret'} readOnly value={webhookResult.secret} className="font-mono text-xs" />
                            <p className="text-[11px] text-warning">
                                Copy this secret now. It will not be shown again.
                            </p>
                        </div>
                        <DialogFooter>
                            <Button onClick={handleClose}>Done</Button>
                        </DialogFooter>
                    </div>
                ) : step === 'type' ? (
                    <div className="space-y-4">
                        {workflow && <div className="space-y-2">
                            <Label htmlFor={prefix + '-owner'}>Owning agent</Label>
                            <Select value={owner} onValueChange={(id) => {
                                setOwner(id)
                                if (eventSourceAgentId === id) setEventSourceAgentId('')
                            }}>
                                <SelectTrigger id={prefix + '-owner'} className="w-full">
                                    <SelectValue placeholder={loadingAgents ? 'Loading agents…' : 'Choose an agent'} />
                                </SelectTrigger>
                                <SelectContent>
                                    {agents.map((agent) => <SelectItem key={agent.id} value={agent.id}>{agent.name || agent.id}</SelectItem>)}
                                </SelectContent>
                            </Select>
                            {agentsError ? <p role="alert" className="text-xs text-danger">{agentsError.message}</p>
                                : !loadingAgents && !agents.length && <p className="text-xs text-brand-main-400">Create an agent before adding a trigger.</p>}
                        </div>}
                        <div className="space-y-2">
                            <Label htmlFor={prefix + '-name'}>Name</Label>
                            <Input id={prefix + '-name'}
                                value={name}
                                onChange={(e) => setName(e.target.value)}
                                placeholder="e.g., Daily Report, GitHub Webhook, On Agent A Complete"
                            />
                        </div>
                        <div className="space-y-2">
                            <Label>Trigger Type</Label>
                            <div className="grid grid-cols-1 gap-2 sm:grid-cols-3">
                                {[
                                    { type: 'cron', label: 'Cron', desc: 'Run on a schedule' },
                                    { type: 'webhook', label: 'Webhook', desc: 'HTTP POST endpoint' },
                                    { type: 'event', label: 'Event', desc: 'On agent completion' },
                                ].map(({ type, label, desc }) => (
                                    <SelectionCard
                                        key={type}
                                        selected={triggerType === type}
                                        className="rounded-md p-3 text-left"
                                        idleClassName="border-brand-main-600 hover:border-brand-main-400"
                                        onClick={() => setTriggerType(type)}
                                    >
                                        <div className="text-sm font-medium text-brand-main-50">{label}</div>
                                        <div className="text-[11px] text-brand-main-300">{desc}</div>
                                    </SelectionCard>
                                ))}
                            </div>
                        </div>
                        <DialogFooter>
                            <Button variant="outline" onClick={handleClose}>Cancel</Button>
                            <Button
                                disabled={!name.trim() || !triggerType || !agentId}
                                onClick={() => setStep('config')}
                            >
                                Next
                            </Button>
                        </DialogFooter>
                    </div>
                ) : step === 'config' ? (
                    <div className="space-y-4">
                        {triggerType === 'cron' && (
                            <>
                                <div className="space-y-2">
                                    <Label htmlFor={prefix + '-expression'}>Cron Expression</Label>
                                    <Input id={prefix + '-expression'}
                                        value={cronExpression}
                                        onChange={(e) => setCronExpression(e.target.value)}
                                        placeholder="*/5 * * * *"
                                        className="font-mono"
                                    />
                                    <p className="text-xs text-brand-main-400">Use five fields for minute, hour, day, month and weekday.</p>
                                    <div className="flex flex-wrap gap-1">
                                        {Object.entries({ Hourly: '0 * * * *', 'Daily at 9': '0 9 * * *', 'Weekdays at 9': '0 9 * * 1-5' }).map(([label, expr]) =>
                                            <Button key={expr} type="button" size="sm" variant="outline" aria-pressed={expr === cronExpression}
                                                onClick={() => setCronExpression(expr)}>{label}</Button>)}
                                    </div>
                                </div>
                                <div className="space-y-2">
                                    <Label htmlFor={prefix + '-timezone'}>Timezone</Label>
                                    <Input id={prefix + '-timezone'}
                                        value={cronTimezone}
                                        onChange={(e) => setCronTimezone(e.target.value)}
                                        placeholder="UTC"
                                    />
                                </div>
                            </>
                        )}

                        {triggerType === 'webhook' && (
                            <div className="text-sm text-brand-main-300">
                                A unique webhook URL and HMAC secret will be generated automatically.
                            </div>
                        )}

                        {triggerType === 'event' && (
                            <>
                                <div className="space-y-2">
                                    <Label htmlFor={prefix + '-source'}>Source Agent</Label>
                                    <Select value={eventSourceAgentId} onValueChange={setEventSourceAgentId}>
                                        <SelectTrigger id={prefix + '-source'}>
                                            <SelectValue placeholder="Select agent..." />
                                        </SelectTrigger>
                                        <SelectContent>
                                            {agents.filter(a => a.id !== agentId).map((a) => (
                                                <SelectItem key={a.id} value={a.id}>{a.name}</SelectItem>
                                            ))}
                                        </SelectContent>
                                    </Select>
                                </div>
                                <div className="space-y-2">
                                    <Label htmlFor={prefix + '-event-type'}>Event Type</Label>
                                    <Select value={eventType} onValueChange={setEventType}>
                                        <SelectTrigger id={prefix + '-event-type'}>
                                            <SelectValue />
                                        </SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value="session.end">Session End</SelectItem>
                                            <SelectItem value="session.error">Session Error</SelectItem>
                                        </SelectContent>
                                    </Select>
                                </div>
                            </>
                        )}

                        {!workflow && <div className="space-y-2">
                            <Label>Run a workflow instead (optional)</Label>
                            <Select
                                value={workflowId || NO_WORKFLOW}
                                onValueChange={(v) => setWorkflowId(v === NO_WORKFLOW ? '' : v)}
                            >
                                <SelectTrigger>
                                    <SelectValue />
                                </SelectTrigger>
                                <SelectContent>
                                    <SelectItem value={NO_WORKFLOW}>No, run this agent</SelectItem>
                                    {workflows.map((w) => (
                                        <SelectItem key={w.id} value={w.id} disabled={!w.enabled}>
                                            <span className="inline-flex items-center gap-1.5">
                                                {w.name || w.id}
                                                {!w.enabled && (
                                                    <span className="text-[10px] text-brand-main-400">Not published</span>
                                                )}
                                            </span>
                                        </SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                            <p className="text-[11px] text-brand-main-400">
                                {workflowId
                                    ? 'Runs the published version of the workflow.'
                                    : 'Only published workflows can be selected.'}
                            </p>
                        </div>}

                        <div className="space-y-2">
                            <Label htmlFor={prefix + '-input'}>{workflowId ? 'Input passed to the workflow (optional)' : 'Input Template (optional)'}</Label>
                            <Textarea id={prefix + '-input'}
                                value={inputTemplate}
                                onChange={(e) => setInputTemplate(e.target.value)}
                                placeholder="Go template using {{.trigger.name}} or {{.payload}}"
                                rows={3}
                                className="font-mono text-xs"
                            />
                        </div>

                        <DialogFooter>
                            <Button variant="outline" onClick={() => setStep('type')}>Back</Button>
                            <Button onClick={() => setStep('limits')} disabled={!configurationComplete}>Next</Button>
                        </DialogFooter>
                    </div>
                ) : (
                    <div className="space-y-4">
                        <div className="grid grid-cols-3 gap-3">
                            <div className="space-y-2">
                                <Label htmlFor={prefix + '-retries'}>Max Retries</Label>
                                <Input id={prefix + '-retries'} type="number" value={maxRetries} onChange={(e) => setMaxRetries(Number(e.target.value))} min={0} max={10} />
                            </div>
                            <div className="space-y-2">
                                <Label htmlFor={prefix + '-timeout'}>Timeout (s)</Label>
                                <Input id={prefix + '-timeout'} type="number" value={timeoutSeconds} onChange={(e) => setTimeoutSeconds(Number(e.target.value))} min={30} max={3600} />
                            </div>
                            <div className="space-y-2">
                                <Label htmlFor={prefix + '-concurrency'}>Max Concurrent</Label>
                                <Input id={prefix + '-concurrency'} type="number" value={maxConcurrent} onChange={(e) => setMaxConcurrent(Number(e.target.value))} min={1} max={50} />
                            </div>
                        </div>

                        {workflow && <p className="rounded-md border border-[var(--es-edge)] px-3 py-2 text-xs leading-5 text-brand-main-200">
                            This creates an active trigger for published v{workflow.version} and later published versions.
                            Trigger runs use real integrations and ignore test pins.
                        </p>}
                        {!limitsValid && <p role="alert" className="text-xs text-danger">Use 0 to 10 retries, a timeout of 30 to 3600 seconds and 1 to 50 concurrent runs.</p>}
                        {createTrigger.error && <p role="alert" className="break-words text-xs text-danger">{createTrigger.error.message}</p>}
                        <DialogFooter>
                            <Button variant="outline" disabled={createTrigger.isPending} onClick={() => { createTrigger.reset(); setStep('config') }}>Back</Button>
                            <Button
                                onClick={handleCreate}
                                disabled={createTrigger.isPending || !limitsValid}
                            >
                                {createTrigger.isPending ? 'Creating…' : workflow ? 'Create active trigger' : 'Create Trigger'}
                            </Button>
                        </DialogFooter>
                    </div>
                )}
            </DialogContent>
        </Dialog>
    )
}
