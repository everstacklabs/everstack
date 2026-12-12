import { ui } from '@everstack/ui'
import { Input } from '@everstack/ui/components'
import { Globe, Workflow as WorkflowIcon } from 'lucide-react'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { usePlaygroundStore, type PlaygroundVariant } from '@/stores/playground-store'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

const fieldCls = 'h-8 font-mono text-xs text-brand-main-50 md:text-xs'
const labelCls = 'text-xs text-brand-main-400'
/** A note under a task's settings: what it does, or what it still needs. */
const noteCls =
    'flex items-center gap-2 rounded-lg bg-[var(--es-control-bg)] px-3 py-2.5 text-xs leading-relaxed text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]'

/**
 * Config editor for a non-prompt task. Workflow tasks are executable through
 * the backend workflow runner; remote/scorer-column tasks remain config-only
 * until their backend runners exist.
 */
export function TaskTypeEditor({ variant }: { variant: PlaygroundVariant }) {
    const updateTaskConfig = usePlaygroundStore((s) => s.updateTaskConfig)

    if (variant.type === 'workflow') {
        return <WorkflowTaskEditor variant={variant} />
    }

    if (variant.type === 'remote') {
        const r = variant.remote ?? {}
        return (
            <div className="flex flex-col gap-3">
                <div className="flex flex-col gap-1.5">
                    <span className={labelCls}>Endpoint</span>
                    <Input
                        value={r.url ?? ''}
                        onChange={(e) => updateTaskConfig(variant.id, { remote: { url: e.target.value } })}
                        placeholder="https://api.your-app.com/v1/run"
                        className={fieldCls}
                    />
                </div>
                <div className="flex flex-col gap-1.5">
                    <span className={labelCls}>Auth header</span>
                    <Input
                        value={r.auth ?? ''}
                        onChange={(e) => updateTaskConfig(variant.id, { remote: { auth: e.target.value } })}
                        placeholder="Bearer ..."
                        className={fieldCls}
                    />
                </div>
                <div className="grid grid-cols-2 gap-2">
                    <div className="flex flex-col gap-1.5">
                        <span className={labelCls}>Input to body path</span>
                        <Input
                            value={r.inputPath ?? ''}
                            onChange={(e) => updateTaskConfig(variant.id, { remote: { inputPath: e.target.value } })}
                            placeholder="body.text"
                            className={fieldCls}
                        />
                    </div>
                    <div className="flex flex-col gap-1.5">
                        <span className={labelCls}>Output from path</span>
                        <Input
                            value={r.outputPath ?? ''}
                            onChange={(e) => updateTaskConfig(variant.id, { remote: { outputPath: e.target.value } })}
                            placeholder="choices[0].text"
                            className={fieldCls}
                        />
                    </div>
                </div>
                <div className={noteCls}>
                    <Globe className="size-4 shrink-0 text-brand-main-400" aria-hidden />
                    Remote task execution needs a backend proxy before it can safely run auth headers and avoid CORS.
                </div>
            </div>
        )
    }

    // scorer task
    return <ScorerTaskEditor variant={variant} />
}

function WorkflowTaskEditor({ variant }: { variant: PlaygroundVariant }) {
    const updateTaskConfig = usePlaygroundStore((s) => s.updateTaskConfig)
    const { data: workflows, isLoading } = useWorkflows({ enabled: true })
    const all = workflows ?? []

    return (
        <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
                <span className={labelCls}>Workflow</span>
                <Select
                    value={variant.workflow?.id ?? ''}
                    onValueChange={(workflowId) => {
                        const workflow = all.find((candidate) => candidate.id === workflowId)
                        updateTaskConfig(variant.id, {
                            workflow: { id: workflowId, name: workflow?.name ?? workflowId },
                        })
                    }}
                >
                    <SelectTrigger className="h-8 text-xs">
                        <SelectValue placeholder={isLoading ? 'Loading workflows...' : 'Pick a workflow'} />
                    </SelectTrigger>
                    <SelectContent>
                        {all.length === 0 ? (
                            <SelectItem value="__none" disabled className="text-xs text-brand-main-400">
                                No enabled workflows
                            </SelectItem>
                        ) : (
                            all.map((workflow) => (
                                <SelectItem key={workflow.id} value={workflow.id} className="text-xs">
                                    {workflow.name}
                                </SelectItem>
                            ))
                        )}
                    </SelectContent>
                </Select>
            </div>
            <div className={noteCls}>
                <WorkflowIcon className="size-4 shrink-0 text-brand-main-400" aria-hidden />
                Runs the selected backend workflow once per sample input or dataset row.
            </div>
        </div>
    )
}

function ScorerTaskEditor({ variant }: { variant: PlaygroundVariant }) {
    const updateTaskConfig = usePlaygroundStore((s) => s.updateTaskConfig)
    const targets = usePlaygroundStore((s) => s.variants.filter((v) => v.id !== variant.id && v.type !== 'scorer'))
    const { data: configs } = useScoreConfigs()
    const ref = variant.scorerRef ?? {}

    return (
        <div className="flex flex-col gap-3">
            <div className="flex flex-col gap-1.5">
                <span className={labelCls}>Scorer</span>
                <Select
                    value={ref.scorerConfigId ?? ''}
                    onValueChange={(v) => updateTaskConfig(variant.id, { scorerRef: { scorerConfigId: v } })}
                >
                    <SelectTrigger className="h-8 text-xs">
                        <SelectValue placeholder="Pick a scorer" />
                    </SelectTrigger>
                    <SelectContent>
                        {(configs ?? []).map((c) => (
                            <SelectItem key={c.id} value={c.id} className="text-xs">
                                {c.name}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>
            <div className="flex flex-col gap-1.5">
                <span className={labelCls}>Grades output of</span>
                <Select
                    value={ref.targetTaskId ?? ''}
                    onValueChange={(v) => updateTaskConfig(variant.id, { scorerRef: { targetTaskId: v } })}
                >
                    <SelectTrigger className="h-8 text-xs">
                        <SelectValue placeholder="Which task's output" />
                    </SelectTrigger>
                    <SelectContent>
                        {targets.map((t, i) => (
                            <SelectItem key={t.id} value={t.id} className="text-xs">
                                {String.fromCharCode(65 + i)} · {t.model || t.type}
                            </SelectItem>
                        ))}
                    </SelectContent>
                </Select>
            </div>
            <div className={noteCls}>
                Grade another task's output as its own column to compare graders or A/B a judge. Running it ships next.
            </div>
        </div>
    )
}
