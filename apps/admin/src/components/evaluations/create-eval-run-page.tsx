import { hasRowInput } from '@/lib/evaluation-template'
import { useMemo, useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowUpRight, ChevronDown, Play, X } from 'lucide-react'
import { Button, Input, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  QUIET_BUTTON,
  QuietIconButton,
} from '@/components/layout/shell/toolbar-controls'
import { PageViews } from '@/components/layout/shell/page-views'
import { ModelPicker } from '@/components/providers/model-picker'
import { usePermissions } from '@/hooks/auth'
import {
  useCreateEvalRun,
  useEvalRun,
  useLaunchEvaluation,
  useSaveEvaluation,
} from '@/hooks/evaluations/use-evals'
import { ExampleSheet } from './example-sheet'
import {
  useCreateDataset,
  useDatasets,
  useDatasetVersions,
} from '@/hooks/evaluations/use-datasets'
import { usePrompts, usePromptVersions } from '@/hooks/evaluations/use-prompts'
import {
  useScoreConfigs,
  useCreateScoreConfig,
} from '@/hooks/evaluations/use-score-configs'
import { useQueryClient } from '@tanstack/react-query'
import { getActiveOrgId } from '@/lib/active-org'
import type { Evaluation, EvaluationDraft } from '@/server/evals'
import type { JsonObject, ScoreConfig } from '@/server/datasets'
import { versionConfig } from '@/server/prompts'
import { automatic, countLabel, scorerKind } from './outcomes'
import {
  newDraft,
  makeCron,
  promptConfig,
  savedDraft,
  scheduleParts,
  type EditorSearch,
} from './definition'
import {
  Check,
  fieldClass,
  fieldHint,
  fieldRow,
  FormRow,
  Picker,
  TimingFields,
  type Timing,
} from './definition-fields'

type Props = { evaluation?: Evaluation; search?: EditorSearch; once?: boolean }

export function CreateEvalRunPage({
  evaluation,
  search = {},
  once = false,
}: Props) {
  const { can } = usePermissions()
  const client = useQueryClient()
  const [handoff] = useState(() =>
    search.task
      ? client.getQueryData<EvaluationDraft>([
          'eval-draft',
          getActiveOrgId(),
          search.task,
        ])
      : undefined,
  )
  const source = useEvalRun(search.fromRun ?? '')
  const canEdit = can(evaluation ? 'resource:edit' : 'resource:create')
  if (!canEdit)
    return (
      <div className="p-5 text-sm text-brand-main-200">
        You need permission to {evaluation ? 'edit' : 'create'} evaluations.
      </div>
    )
  if (search.fromRun && !source.data)
    return source.isPending ? (
      <SkelRows label="Loading run settings" />
    ) : (
      <div className="p-5 text-sm text-brand-main-200" role="alert">
        Could not load that run.{' '}
        <Link to="/evaluations/new" className="underline">
          Start with a blank eval
        </Link>
      </div>
    )
  const draft = evaluation
    ? savedDraft(evaluation)
    : newDraft(search, source.data)
  if (search.task && !handoff)
    return (
      <div className="p-5 text-sm text-brand-main-200" role="alert">
        The Playground draft is no longer in this tab.{' '}
        <Link to="/evaluations/playgrounds" className="underline">
          Return to Playground
        </Link>
      </div>
    )
  return (
    <DefinitionEditor
      key={evaluation?.id || search.fromRun || search.task || 'new'}
      initial={handoff ?? draft}
      search={search}
      once={once}
    />
  )
}

function DefinitionEditor({
  initial,
  search,
  once,
}: {
  initial: EvaluationDraft
  search: EditorSearch
  once: boolean
}) {
  const navigate = useNavigate()
  const [draft, setDraft] = useState(initial)
  const update = (fields: Partial<EvaluationDraft>) =>
    setDraft((prev) => ({ ...prev, ...fields }))
  const [mode, setMode] = useState<'model' | 'prompt' | 'snapshot'>(
    search.prompt
      ? 'prompt'
      : initial.evalConfig?.prompt_messages
        ? 'snapshot'
        : 'model',
  )
  const [promptId, setPromptId] = useState(
    search.prompt ??
      (typeof initial.evalConfig?.prompt_id === 'string'
        ? initial.evalConfig.prompt_id
        : ''),
  )
  const [version, setVersion] = useState(search.promptVersion)
  const [timing, setTiming] = useState<Timing>(() => ({
    ...scheduleParts(initial.cronExpression),
    custom: initial.cronExpression,
    timezone: initial.timezone,
    enabled: initial.enabled,
  }))
  const [limits, setLimits] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      initial.gates.map((g) => [g.scorerConfigId, String(g.minimum)]),
    ),
  )
  const [message, setMessage] = useState('')
  const [saved, setSaved] = useState<Evaluation>()
  const [submit, setSubmit] = useState<'save' | 'run'>()
  const [model, setModel] = useState<string>()
  const [appendInput, setAppendInput] = useState(true)
  const retrieval = initial.evalConfig?.retrieval
  const original =
    retrieval && typeof retrieval === 'object' && !Array.isArray(retrieval)
      ? retrieval
      : {}
  const [retrieving, setRetrieving] = useState(original.enabled === true)
  const [collections, setCollections] = useState(
    Array.isArray(original.vector_collections)
      ? original.vector_collections.join(', ')
      : '',
  )
  const [topK, setTopK] = useState(String(original.top_k ?? 5))
  const [includeTrace, setIncludeTrace] = useState(
    original.include_trace_context !== false,
  )

  const createDataset = useCreateDataset()
  const [naming, setNaming] = useState(false)
  const [datasetName, setDatasetName] = useState('')
  const [addExample, setAddExample] = useState(false)
  const datasets = useDatasets()
  const versions = useDatasetVersions(draft.datasetId)
  const scorers = useScoreConfigs()
  const prompts = usePrompts()
  const promptVersions = usePromptVersions(promptId)
  const save = useSaveEvaluation()
  const launch = useLaunchEvaluation()
  const runOnce = useCreateEvalRun()
  const error = save.error || launch.error || runOnce.error
  const busy = !!submit
  const dataset = datasets.data?.find((d) => d.id === draft.datasetId)
  const pinned = versions.data?.find((v) => v.id === draft.datasetVersionId)
  const examples = draft.datasetVersionId
    ? pinned?.itemCount
    : dataset?.itemCount
  const prompt = prompts.data?.find((p) => p.id === promptId)
  const selected = promptVersions.data?.find(
    (v) => v.version === (version ?? prompt?.latestVersion),
  )
  const promptNeedsInput =
    !!selected && !selected.messages.some((m) => hasRowInput(m.content))
  const selectedModel =
    model ??
    (mode === 'prompt' ? versionConfig(selected).model : undefined) ??
    draft.evalTargetId
  const selectable = useMemo(
    () => scorers.data?.filter(automatic) ?? [],
    [scorers.data],
  )
  const selectedScorers = draft.scorerConfigIds.map((id) =>
    selectable.find((sc) => sc.id === id),
  )
  const useSchedule = !once && timing.mode !== 'off'
  const snapshot = Array.isArray(initial.evalConfig?.prompt_messages)
  const canRun = !datasets.isPending && !scorers.isPending && !!examples
  const minError = Object.values(limits).some(
    (n) =>
      !n.trim() ||
      !Number.isFinite(Number(n)) ||
      Number(n) < 0 ||
      Number(n) > 1,
  )
  const issue = !selectedModel.trim()
    ? 'Choose a model.'
    : mode === 'prompt' && !selected
      ? 'Choose a saved prompt version.'
      : !dataset
        ? 'Choose a dataset.'
        : draft.datasetVersionId && !pinned
          ? 'Choose an available dataset version.'
          : !draft.scorerConfigIds.length && !once
            ? 'Add an automated scorer.'
            : selectedScorers.some((sc) => !sc)
              ? 'Remove unavailable scorers.'
              : minError
                ? 'Enter a minimum from 0 to 1.'
                : retrieving &&
                    (!Number.isInteger(Number(topK)) ||
                      Number(topK) < 1 ||
                      Number(topK) > 100)
                  ? 'Retrieve between 1 and 100 results.'
                  : useSchedule &&
                      (!timing.timezone.trim() ||
                        !(timing.mode === 'custom'
                          ? timing.custom.trim()
                          : timing.time))
                    ? 'Complete the schedule.'
                    : !examples && useSchedule && timing.enabled
                      ? 'Add examples or pause the schedule.'
                      : !draft.name.trim()
                        ? 'Give this eval a name.'
                        : ''
  const back = () =>
    draft.id
      ? void navigate({
          to: '/evaluations/$evaluationId',
          params: { evaluationId: draft.id },
        })
      : once
        ? void navigate({ to: '/evaluations/runs' })
        : void navigate({ to: '/evaluations' })

  function add(s: ScoreConfig) {
    if (draft.scorerConfigIds.includes(s.id)) return
    update({ scorerConfigIds: [...draft.scorerConfigIds, s.id] })
    if (s.passThreshold !== undefined && s.outputType !== 'categorical')
      setLimits((prev) => ({ ...prev, [s.id]: String(s.passThreshold) }))
  }
  function removeLimit(id: string) {
    setLimits((prev) => {
      const next = { ...prev }
      delete next[id]
      return next
    })
  }

  async function persist(start: boolean) {
    if (busy || issue || (start && !canRun)) return
    setSubmit(start ? 'run' : 'save')
    setMessage('')
    let definition = saved
    try {
      const config: JsonObject =
        mode === 'prompt' && selected
          ? promptConfig(
              selected,
              prompt?.name ?? '',
              promptNeedsInput && appendInput,
            )
          : mode === 'snapshot' || (!snapshot && mode === 'model')
            ? { ...initial.evalConfig }
            : {}
      delete config.retrieval
      delete config.dataset_version_id
      delete config.model
      if (retrieving)
        config.retrieval = {
          enabled: true,
          vector_collections: collections
            .split(',')
            .map((c) => c.trim())
            .filter(Boolean),
          top_k: Number(topK),
          include_trace_context: includeTrace,
        }
      const data: EvaluationDraft = {
        ...draft,
        name: draft.name.trim(),
        evalConfig: config,
        evalTargetId: selectedModel,
        evalTargetType: 'model',
        gates: draft.scorerConfigIds.flatMap((scorerConfigId) =>
          limits[scorerConfigId] !== undefined
            ? [{ scorerConfigId, minimum: Number(limits[scorerConfigId]) }]
            : [],
        ),
        cronExpression: useSchedule
          ? makeCron(timing.mode, timing.time, timing.custom)
          : '',
        timezone: timing.timezone.trim() || 'UTC',
        enabled: useSchedule && timing.enabled,
      }
      if (once) {
        const { evalRun } = await runOnce.mutateAsync({
          ...data,
          evalConfig: config,
        })
        if (!evalRun) throw new Error('The server did not return a run.')
        void navigate({
          to: '/evaluations/runs/$runId',
          params: { runId: evalRun.id },
        })
        return
      }
      if (!definition) {
        definition = await save.mutateAsync(data)
        setSaved(definition)
      }
      if (start) {
        const run = await launch.mutateAsync(definition)
        void navigate({
          to: '/evaluations/runs/$runId',
          params: { runId: run.id },
        })
      } else {
        void navigate({
          to: '/evaluations/$evaluationId',
          params: { evaluationId: definition.id },
        })
      }
    } catch (err) {
      setMessage(
        err instanceof Error ? err.message : 'Could not complete this request.',
      )
    } finally {
      setSubmit(undefined)
    }
  }

  return (
    <div className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100">
      <PageToolbar>
        <DetailHeading
          backTo={
            draft.id
              ? `/evaluations/${draft.id}`
              : once
                ? '/evaluations/runs'
                : '/evaluations'
          }
          backLabel={draft.id ? 'Evaluation' : once ? 'All runs' : 'Evals'}
          title={once ? 'One-time run' : draft.id ? 'Edit eval' : 'New eval'}
        />
        {!draft.id && !search.task && (
          <Link
            className={cn(QUIET_BUTTON, 'ml-auto')}
            to={once ? '/evaluations/new' : '/evaluations/runs/new'}
            search={search}
          >
            {once ? 'Create a reusable eval' : 'One-time run'}
            <ArrowUpRight />
          </Link>
        )}
      </PageToolbar>
      <fieldset
        disabled={busy || !!saved}
        className="min-h-0 min-w-0 flex-1 overflow-y-auto scrollbar-macos"
      >
        <FormRow title="Check">
          <PageViews<'model' | 'prompt' | 'snapshot'>
            label="Evaluation target"
            value={mode}
            onChange={setMode}
            tabs={[
              { key: 'model', label: 'Model' },
              { key: 'prompt', label: 'Saved prompt' },
              ...(snapshot
                ? [{ key: 'snapshot' as const, label: 'Captured prompt' }]
                : []),
            ]}
          />
          <div className={fieldRow}>
            {mode === 'prompt' && (
              <>
                <Picker
                  value={promptId}
                  onChange={(id) => {
                    setPromptId(id)
                    setVersion(undefined)
                    setAppendInput(true)
                  }}
                  placeholder="Choose prompt"
                  options={(prompts.data ?? []).map((p) => ({
                    id: p.id,
                    label: p.name,
                  }))}
                  disabled={!prompts.data?.length}
                />
                {promptId && (
                  <Picker
                    value={selected ? String(selected.version) : ''}
                    onChange={(v) => setVersion(Number(v))}
                    placeholder="Choose prompt version"
                    options={(promptVersions.data ?? []).map((v) => ({
                      id: String(v.version),
                      label: `v${v.version}${v.labels.length ? ` · ${v.labels.join(', ')}` : ''}`,
                    }))}
                  />
                )}
                <span className={fieldHint}>on</span>
              </>
            )}
            <ModelPicker
              value={selectedModel}
              onChange={setModel}
              placeholder="Choose a model"
              className="h-8 rounded-md border-[var(--es-edge-strong)] bg-transparent text-[13px] !text-brand-main-100"
            />
          </div>
          {mode === 'model' && (
            <p className={fieldHint}>
              Send each example straight to the model. Expected answers stay
              with the scorers.
            </p>
          )}
          {mode === 'snapshot' && (
            <p className={fieldHint}>
              Use the messages and settings captured with{' '}
              {search.task ? 'this Playground task' : 'the original evaluation'}
              .
            </p>
          )}
          {mode === 'prompt' && (
            <>
              {prompts.isError || promptVersions.isError ? (
                <p role="alert" className="text-danger">
                  Could not load prompts.{' '}
                  <button
                    onClick={() =>
                      void (
                        prompts.isError ? prompts : promptVersions
                      ).refetch()
                    }
                    className="underline"
                  >
                    Retry
                  </button>
                </p>
              ) : !prompts.isPending && !prompts.data?.length ? (
                <Link to="/evaluations/prompts-library" className="underline">
                  Create a prompt in the library
                </Link>
              ) : (
                <p className={fieldHint}>
                  This eval keeps the selected version even if its labels move.
                </p>
              )}
              {promptNeedsInput && (
                <Check checked={appendInput} onChange={setAppendInput}>
                  Append each example as a user message
                </Check>
              )}
              {selected && (
                <details className="max-w-3xl">
                  <summary className="w-fit cursor-pointer text-brand-main-200">
                    Preview messages
                  </summary>
                  {selected.messages.map((m, i) => (
                    <div
                      key={i}
                      className="mt-2 whitespace-pre-wrap break-words border-l border-[var(--es-edge-strong)] pl-3"
                    >
                      <span className={fieldHint}>{m.role}</span>
                      <p>{m.content}</p>
                    </div>
                  ))}
                  {promptNeedsInput && appendInput && (
                    <p className="mt-2 border-l border-[var(--es-edge-strong)] pl-3">
                      {'{{input}}'}
                    </p>
                  )}
                </details>
              )}
            </>
          )}
        </FormRow>
        <FormRow title="Against">
          <div className={fieldRow}>
            <Picker
              placeholder="Choose dataset"
              value={draft.datasetId}
              onChange={(datasetId) =>
                update({ datasetId, datasetVersionId: '' })
              }
              disabled={!!draft.id || !datasets.data?.length}
              options={(datasets.data ?? []).map((ds) => ({
                id: ds.id,
                label: ds.name,
              }))}
            />
            {dataset && (
              <Picker
                value={draft.datasetVersionId || 'active'}
                placeholder="Dataset version"
                onChange={(id) =>
                  update({ datasetVersionId: id === 'active' ? '' : id })
                }
                options={[
                  {
                    id: 'active',
                    label: `Latest · ${countLabel(dataset.itemCount, 'example')}`,
                  },
                  ...(versions.data ?? []).map((v) => ({
                    id: v.id,
                    label: `v${v.versionNumber}${v.label ? ` · ${v.label}` : ''} · ${countLabel(v.itemCount, 'example')}`,
                  })),
                ]}
              />
            )}
            {dataset && !pinned && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => setAddExample(true)}
              >
                Add examples
              </button>
            )}
            {dataset && (
              <Link
                className={QUIET_BUTTON}
                to="/evaluations/datasets/$datasetId"
                params={{ datasetId: dataset.id }}
                search={{ version: draft.datasetVersionId || undefined }}
                target="_blank"
              >
                Open dataset
                <ArrowUpRight />
              </Link>
            )}
            {!draft.id && !naming && (
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => setNaming(true)}
              >
                New dataset
              </button>
            )}
          </div>
          {naming && (
            <div className={fieldRow}>
              <Input
                className={cn(fieldClass, 'max-w-64')}
                aria-label="New dataset name"
                placeholder="Dataset name"
                autoFocus
                value={datasetName}
                onChange={(e) => setDatasetName(e.target.value)}
              />
              <Button
                type="button"
                size="sm"
                disabled={!datasetName.trim() || createDataset.isPending}
                onClick={() => {
                  createDataset.mutate(
                    { name: datasetName.trim() },
                    {
                      onSuccess: (res) => {
                        if (!res.dataset) return
                        update({
                          datasetId: res.dataset.id,
                          datasetVersionId: '',
                        })
                        setDatasetName('')
                        setNaming(false)
                        setAddExample(true)
                      },
                    },
                  )
                }}
              >
                Create and add examples
              </Button>
              <button
                type="button"
                className={QUIET_BUTTON}
                onClick={() => {
                  setNaming(false)
                  createDataset.reset()
                }}
              >
                Cancel
              </button>
              {createDataset.error && (
                <p role="alert" className="text-xs text-danger">
                  {createDataset.error.message}
                </p>
              )}
            </div>
          )}
          {addExample && dataset && (
            <ExampleSheet
              datasetId={dataset.id}
              draft={{}}
              onClose={() => setAddExample(false)}
            />
          )}
          {datasets.isError || versions.isError ? (
            <p className="text-danger" role="alert">
              Could not load {datasets.isError ? 'datasets' : 'versions'}.{' '}
              <button
                className="underline"
                onClick={() =>
                  void (datasets.isError ? datasets : versions).refetch()
                }
              >
                Retry
              </button>
            </p>
          ) : (
            <p className={fieldHint}>
              {!dataset
                ? 'Choose a set of input examples and expected answers.'
                : examples === 0
                  ? 'Add examples before you run this eval.'
                  : pinned
                    ? 'This run uses a fixed set of examples.'
                    : 'New runs use all active examples at launch.'}
              {draft.id ? ' Create a new eval to change datasets.' : ''}
            </p>
          )}
        </FormRow>
        <FormRow title="Grade with">
          <div className={fieldRow}>
            {draft.scorerConfigIds.map((id, i) => (
              <div
                key={id}
                className="inline-flex max-w-full items-center gap-2 rounded-md bg-[var(--es-hover)] pl-2.5"
              >
                <span className="truncate">
                  {selectedScorers[i]?.name ??
                    (scorers.isPending ? 'Loading…' : 'Unavailable scorer')}
                </span>
                <QuietIconButton
                  label="Remove scorer"
                  icon={<X />}
                  onClick={() => {
                    update({
                      scorerConfigIds: draft.scorerConfigIds.filter(
                        (k) => k !== id,
                      ),
                    })
                    removeLimit(id)
                  }}
                />
              </div>
            ))}
            {selectable.some(
              (sc) => !draft.scorerConfigIds.includes(sc.id),
            ) && (
              <Picker
                value=""
                onChange={(id) => {
                  const s = selectable.find((sc) => sc.id === id)
                  if (s) add(s)
                }}
                placeholder="Add a scorer"
                options={selectable
                  .filter((s) => !draft.scorerConfigIds.includes(s.id))
                  .map((sc) => ({ id: sc.id, label: sc.name }))}
              />
            )}
            <Link
              className={QUIET_BUTTON}
              to="/evaluations/score-configs/new"
              target="_blank"
            >
              New scorer
              <ArrowUpRight />
            </Link>
          </div>
          {scorers.isError ? (
            <p role="alert" className="text-danger">
              Could not load scorers.{' '}
              <button
                className="underline"
                onClick={() => void scorers.refetch()}
              >
                Retry
              </button>
            </p>
          ) : !scorers.isPending && !selectable.length ? (
            <StarterScorer onCreated={add} />
          ) : (
            <p className={fieldHint}>
              Automated scorers grade every response. Use Review for human
              grades.
            </p>
          )}
          <details className="group w-full max-w-2xl">
            <summary className="flex w-fit cursor-pointer list-none items-center gap-1 text-xs text-brand-main-200">
              <ChevronDown className="size-3 -rotate-90 group-open:rotate-0" />
              Context retrieval{retrieving ? ' · On' : ''}
            </summary>
            <div className="mt-2 space-y-2">
              <Check checked={retrieving} onChange={setRetrieving}>
                Retrieve context for scorers
              </Check>
              {retrieving && (
                <>
                  <div className={fieldRow}>
                    <Input
                      aria-label="Vector collection IDs"
                      className={cn(fieldClass, 'w-80')}
                      value={collections}
                      onChange={(e) => setCollections(e.target.value)}
                      placeholder="Comma-separated collection IDs"
                    />
                    <label className={fieldRow}>
                      Top results
                      <Input
                        type="number"
                        className={cn(fieldClass, 'w-20')}
                        min={1}
                        max={100}
                        value={topK}
                        onChange={(e) => setTopK(e.target.value)}
                      />
                    </label>
                  </div>
                  <Check checked={includeTrace} onChange={setIncludeTrace}>
                    Include context from the source trace
                  </Check>
                </>
              )}
            </div>
          </details>
        </FormRow>
        {!once && (
          <FormRow title="Pass when">
            {selectedScorers.some(Boolean) ? (
              selectedScorers.map(
                (sc) =>
                  sc && (
                    <div key={sc.id} className={fieldRow}>
                      {sc.outputType === 'categorical' ? (
                        <span>{sc.name} records a category.</span>
                      ) : (
                        <>
                          <Check
                            checked={limits[sc.id] !== undefined}
                            onChange={(on) =>
                              on
                                ? setLimits((prev) => ({
                                    ...prev,
                                    [sc.id]: String(sc.passThreshold ?? 0.9),
                                  }))
                                : removeLimit(sc.id)
                            }
                          >
                            <span className="w-40 truncate">{sc.name}</span>
                          </Check>
                          {limits[sc.id] !== undefined ? (
                            <label className={fieldRow}>
                              {sc.outputType === 'boolean'
                                ? 'Share true'
                                : 'Mean score'}{' '}
                              is at least
                              <Input
                                className={cn(fieldClass, 'w-24 tabular-nums')}
                                type="number"
                                min={0}
                                max={1}
                                step="any"
                                value={limits[sc.id]}
                                onChange={(e) =>
                                  setLimits((prev) => ({
                                    ...prev,
                                    [sc.id]: e.target.value,
                                  }))
                                }
                              />
                            </label>
                          ) : (
                            <span className={fieldHint}>Report only</span>
                          )}
                        </>
                      )}
                    </div>
                  ),
              )
            ) : (
              <p className={fieldHint}>
                Select a scorer to set an optional minimum.
              </p>
            )}
            {Object.keys(limits).length > 0 && (
              <p className={fieldHint}>
                All minimums must hold across every example. Enter 0.9 for 90%.
              </p>
            )}
          </FormRow>
        )}
        {!once && <TimingFields value={timing} set={setTiming} />}
        <FormRow title={once ? 'Run name' : 'Eval name'}>
          <Input
            aria-label="Name"
            className={cn(fieldClass, 'max-w-md')}
            placeholder="Refund policy answers"
            value={draft.name}
            maxLength={512}
            onChange={(e) => update({ name: e.target.value })}
          />
          <Input
            aria-label="Description"
            className={cn(fieldClass, 'max-w-xl')}
            placeholder="What does this test check? (optional)"
            value={draft.description}
            onChange={(e) => update({ description: e.target.value })}
          />
        </FormRow>
      </fieldset>
      {(message || saved) && (
        <div
          className="border-t border-[var(--es-edge)] px-4 py-2 text-[13px]"
          role="alert"
        >
          {saved && (
            <p>
              Eval saved. You can retry the run without saving a second copy.
            </p>
          )}
          {isPlanLimitError(error) ? (
            <PlanLimitNotice error={error} />
          ) : (
            <span className="text-danger">{message}</span>
          )}
        </div>
      )}
      <div className="flex flex-wrap items-center justify-end gap-2 border-t border-[var(--es-edge)] px-4 py-3">
        <p className={cn(fieldHint, 'mr-auto')} aria-live="polite">
          {issue ||
            (examples
              ? `${countLabel(examples, 'example')} · ${countLabel(selectedScorers.filter((s) => s && scorerKind(s) === 'llm_judge').length, 'judge')} per example`
              : 'Add examples before running.')}
        </p>
        {!saved && (
          <button
            type="button"
            className={QUIET_BUTTON}
            onClick={back}
            disabled={busy}
          >
            Cancel
          </button>
        )}
        {!once && (
          <Button
            variant="outline"
            size="sm"
            disabled={busy || !!issue}
            onClick={() => void persist(false)}
          >
            {saved
              ? 'Open eval'
              : submit === 'save'
                ? 'Saving…'
                : draft.id
                  ? 'Save changes'
                  : 'Create eval'}
          </Button>
        )}
        <Button
          size="sm"
          disabled={busy || !!issue || !canRun}
          onClick={() => void persist(true)}
        >
          <Play className="size-3.5" />
          {submit === 'run'
            ? 'Starting…'
            : once
              ? 'Start run'
              : saved
                ? 'Retry run'
                : draft.id
                  ? 'Save and run'
                  : 'Create and run'}
        </Button>
      </div>
    </div>
  )
}

function StarterScorer({ onCreated }: { onCreated: (s: ScoreConfig) => void }) {
  const create = useCreateScoreConfig()
  async function add() {
    try {
      const { scoreConfig } = await create.mutateAsync({
        name: 'Exact match',
        dataType: 'BUILTIN_EXACT_MATCH',
        scorerType: 'builtin',
        outputType: 'boolean',
        description: 'Checks whether the response matches the expected answer.',
      })
      if (scoreConfig) onCreated(scoreConfig)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Could not add scorer.')
    }
  }
  return (
    <div className={fieldRow}>
      <Button
        size="sm"
        variant="outline"
        onClick={() => void add()}
        disabled={create.isPending}
      >
        Create exact match scorer
      </Button>
      <span className={fieldHint}>
        Checks each response against its expected answer.
      </span>
    </div>
  )
}
