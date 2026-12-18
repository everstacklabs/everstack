import { ui } from '@everstack/ui'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import {
  usePlaygroundStore,
  type PlaygroundVariant,
} from '@/stores/playground-store'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

import {
  EvaluationField,
  evaluationInputClass,
  evaluationSelectContentClass,
  evaluationSelectTriggerClass,
} from '@/components/evaluations/evaluation-form'
import { fieldHint } from '@/components/evaluations/definition-fields'

const fieldCls = `${evaluationInputClass} w-full rounded-md border px-2.5 outline-none`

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
      <div className="flex flex-col gap-5">
        <EvaluationField label="Endpoint">
          <input
            value={r.url ?? ''}
            onChange={(e) =>
              updateTaskConfig(variant.id, { remote: { url: e.target.value } })
            }
            placeholder="https://api.your-app.com/v1/run"
            className={`${fieldCls} font-mono`}
          />
        </EvaluationField>
        <EvaluationField label="Auth header">
          <input
            value={r.auth ?? ''}
            onChange={(e) =>
              updateTaskConfig(variant.id, { remote: { auth: e.target.value } })
            }
            placeholder="Bearer …"
            className={`${fieldCls} font-mono`}
          />
        </EvaluationField>
        <div className="grid grid-cols-2 gap-2">
          <EvaluationField label="Input → body">
            <input
              value={r.inputPath ?? ''}
              onChange={(e) =>
                updateTaskConfig(variant.id, {
                  remote: { inputPath: e.target.value },
                })
              }
              placeholder="body.text"
              className={`${fieldCls} font-mono`}
            />
          </EvaluationField>
          <EvaluationField label="Output ← path">
            <input
              value={r.outputPath ?? ''}
              onChange={(e) =>
                updateTaskConfig(variant.id, {
                  remote: { outputPath: e.target.value },
                })
              }
              placeholder="choices[0].text"
              className={`${fieldCls} font-mono`}
            />
          </EvaluationField>
        </div>
        <p className={fieldHint}>
          Remote tasks cannot run yet. They need a backend proxy to send auth
          headers safely and avoid CORS.
        </p>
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
    <div className="flex flex-col gap-5">
      <EvaluationField label="Workflow">
        <Select
          value={variant.workflow?.id ?? ''}
          onValueChange={(workflowId) => {
            const workflow = all.find(
              (candidate) => candidate.id === workflowId,
            )
            updateTaskConfig(variant.id, {
              workflow: { id: workflowId, name: workflow?.name ?? workflowId },
            })
          }}
        >
          <SelectTrigger className={evaluationSelectTriggerClass}>
            <SelectValue
              placeholder={
                isLoading ? 'Loading workflows...' : 'Pick a workflow'
              }
            />
          </SelectTrigger>
          <SelectContent className={evaluationSelectContentClass}>
            {all.length === 0 ? (
              <SelectItem value="__none" disabled className="text-sm">
                No enabled workflows
              </SelectItem>
            ) : (
              all.map((workflow) => (
                <SelectItem
                  key={workflow.id}
                  value={workflow.id}
                  className="text-sm"
                >
                  {workflow.name}
                </SelectItem>
              ))
            )}
          </SelectContent>
        </Select>
      </EvaluationField>
      <p className={fieldHint}>
        Runs the workflow once for each input or dataset row.
      </p>
    </div>
  )
}

function ScorerTaskEditor({ variant }: { variant: PlaygroundVariant }) {
  const updateTaskConfig = usePlaygroundStore((s) => s.updateTaskConfig)
  const targets = usePlaygroundStore((s) => s.variants).filter(
    (v) => v.id !== variant.id && v.type !== 'scorer',
  )
  const { data: configs } = useScoreConfigs()
  const ref = variant.scorerRef ?? {}

  return (
    <div className="flex flex-col gap-5">
      <EvaluationField label="Scorer">
        <Select
          value={ref.scorerConfigId ?? ''}
          onValueChange={(v) =>
            updateTaskConfig(variant.id, { scorerRef: { scorerConfigId: v } })
          }
        >
          <SelectTrigger className={evaluationSelectTriggerClass}>
            <SelectValue placeholder="Pick a scorer" />
          </SelectTrigger>
          <SelectContent className={evaluationSelectContentClass}>
            {(configs ?? []).map((c) => (
              <SelectItem key={c.id} value={c.id} className="text-sm">
                {c.name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </EvaluationField>
      <EvaluationField label="Grades output of">
        <Select
          value={ref.targetTaskId ?? ''}
          onValueChange={(v) =>
            updateTaskConfig(variant.id, { scorerRef: { targetTaskId: v } })
          }
        >
          <SelectTrigger className={evaluationSelectTriggerClass}>
            <SelectValue placeholder="Which task's output" />
          </SelectTrigger>
          <SelectContent className={evaluationSelectContentClass}>
            {targets.map((t, i) => (
              <SelectItem key={t.id} value={t.id} className="text-sm">
                {String.fromCharCode(65 + i)} · {t.model || t.type}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </EvaluationField>
      <p className={fieldHint}>
        Grades another task's output in its own column, to compare graders or
        judges. Scorer tasks cannot run yet.
      </p>
    </div>
  )
}
