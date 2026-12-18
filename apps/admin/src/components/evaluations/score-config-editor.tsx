import { useEffect, useMemo, useRef, useState } from 'react'
import { usePermissions } from '@/hooks/auth'
import { Link, useNavigate } from '@tanstack/react-router'
import { Button, toast } from '@everstack/ui/components'
import { Segmented, SkelBlock, SkelRows } from '@everstack/ui/rows'
import { ui } from '@everstack/ui'
import {
  Hash,
  Check,
  FlaskConical,
  Play,
  Plus,
  SlidersHorizontal,
  Trash2,
} from 'lucide-react'
import {
  BuiltinSettings,
  readBuiltinParams,
  encodeBuiltinParams,
} from './builtin-settings'
import type {
  BuiltinMetric,
  ScoreConfig,
  CreateScoreConfigParams,
} from '@/server/datasets'
import {
  useBuiltinMetrics,
  useCreateScoreConfig,
  useScoreConfigs,
  useUpdateScoreConfig,
} from '@/hooks/evaluations/use-score-configs'
import { scoreOutput, type ScoreMap } from '@/server/scoring'
import { ModelPicker } from '@/components/providers/model-picker'
import { CodeEditor } from '@/components/deployments/functions/code-editor'
import { codeExamples, type CodeLanguage } from './code-examples'
import { MustacheTextarea } from './mustache-textarea'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ScorerHistory } from './score-history'
import { PageViews } from '@/components/layout/shell/page-views'
import { templateVariableClass } from './template-textarea'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  PrimaryAction,
  QUIET_BUTTON,
  QuietIconButton,
} from '@/components/layout/shell/toolbar-controls'
import {
  EvaluationField,
  evaluationErrorClass,
  evaluationInputClass,
  evaluationSelectContentClass,
  evaluationSelectTriggerClass,
} from './evaluation-form'
import {
  DagPathBreadcrumb,
  DagScorerEditor,
  clearedDagDefinition,
  decodeDagDefinition,
  encodeDagDefinition,
  parseDagPath,
  starterDagDraft,
  validateDagDraft,
  type DagDraft,
  type DagPath,
} from './score-config-dag-editor'
import { GEvalRamp } from './geval-ramp'

const {
  Input,
  Popover,
  PopoverContent,
  PopoverTrigger,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
} = ui

// Implementation type: how the score is computed. Maps to scorer_type on the
// wire and to a legacy data_type (which the backend command still validates).
type ScorerType = 'builtin' | 'llm_judge' | 'dag' | CodeLanguage | 'manual'
type OutputType = 'numeric' | 'boolean' | 'categorical' | 'choice'
type MessageDraft = { role: string; content: string }
type ChoiceDraft = { choice: string; score: string }

type Draft = {
  name: string
  slug: string
  slugTouched: boolean
  description: string
  scorerType: ScorerType
  outputType: OutputType
  messages: MessageDraft[]
  evalModel: string
  temperature: string
  topP: string
  maxTokens: string
  choiceScores: ChoiceDraft[]
  useCot: boolean
  passThreshold: string
  minValue: string
  maxValue: string
  codeDrafts: Partial<Record<CodeLanguage, string>>
  categories: string
  check: string
  params: ReturnType<typeof readBuiltinParams>
  dag: DagDraft
}

const TYPE_OPTIONS: { value: ScorerType; label: string }[] = [
  { value: 'builtin', label: 'Built-in' },
  { value: 'llm_judge', label: 'LLM judge' },
  { value: 'dag', label: 'Decision graph' },
  { value: 'typescript', label: 'TypeScript' },
  { value: 'javascript', label: 'JavaScript' },
  { value: 'python', label: 'Python' },
  { value: 'manual', label: 'Human review' },
]

// Output types for an LLM judge (Score / Choice / Categorical / Boolean).
const JUDGE_OUTPUTS: { value: OutputType; label: string; hint: string }[] = [
  { value: 'numeric', label: 'Score', hint: '0–1 number' },
  { value: 'choice', label: 'Choice', hint: 'label → score' },
  { value: 'categorical', label: 'Categorical', hint: 'pick a label' },
  { value: 'boolean', label: 'Boolean', hint: 'pass / fail' },
]

const emptyDraft: Draft = {
  name: '',
  slug: '',
  slugTouched: false,
  description: '',
  scorerType: 'llm_judge',
  outputType: 'numeric',
  messages: [{ role: 'user', content: '' }],
  evalModel: '',
  temperature: '',
  topP: '',
  maxTokens: '',
  choiceScores: [
    { choice: 'A', score: '1' },
    { choice: 'B', score: '0' },
  ],
  useCot: false,
  passThreshold: '',
  minValue: '',
  maxValue: '',
  codeDrafts: {},
  categories: '',
  check: 'builtin_exact_match',
  params: {},
  dag: starterDagDraft(),
}

function slugify(name: string): string {
  return name
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
}

function isCodeType(t: ScorerType): t is CodeLanguage {
  return t === 'typescript' || t === 'javascript' || t === 'python'
}

// Map the implementation type to a legacy data_type value (the backend command
// validates data_type ∈ {NUMERIC,CATEGORICAL,BOOLEAN,LLM_JUDGE,CODE_SCORER}).
function dataTypeFor(d: Draft): string {
  // DAG scorers dispatch on dag_definition presence; LLM_JUDGE is the closest
  // legacy data_type (nodes run through the judge gateway path).
  if (d.scorerType === 'builtin') return d.check.toUpperCase()
  if (d.scorerType === 'llm_judge' || d.scorerType === 'dag') return 'LLM_JUDGE'
  if (isCodeType(d.scorerType)) return 'CODE_SCORER'
  return d.outputType.toUpperCase() // manual: NUMERIC | BOOLEAN | CATEGORICAL
}

const CATEGORY_LABELS: Record<string, string> = {
  rag: 'RAG',
  safety: 'Safety',
  quality: 'Quality',
  agent: 'Agents',
  agentic: 'Agents',
  conversation: 'Chat',
  conversational: 'Chat',
}

/** Judge templates grouped by category, in the order categories first appear. */
function templateGroups(metrics: BuiltinMetric[]) {
  const groups = new Map<string, BuiltinMetric[]>()
  for (const metric of metrics) {
    const key = metric.category.trim().toLowerCase() || 'other'
    const label =
      CATEGORY_LABELS[key] ?? key.charAt(0).toUpperCase() + key.slice(1)
    groups.set(label, [...(groups.get(label) ?? []), metric])
  }
  return [...groups.entries()]
}

function draftFromMetric(metric: BuiltinMetric): Draft {
  const scorerType = (metric.scorerType as ScorerType) || 'llm_judge'
  const outputType = (metric.outputType as OutputType) || 'numeric'
  const messages: MessageDraft[] =
    metric.messages && metric.messages.length > 0
      ? metric.messages.map((m) => ({
          role: m.role || 'user',
          content: m.content,
        }))
      : [{ role: 'user', content: metric.evalPrompt || '' }]
  return {
    ...emptyDraft,
    check:
      scorerType === 'builtin'
        ? metric.dataType.toLowerCase()
        : emptyDraft.check,
    name: metric.name,
    slug: slugify(metric.name),
    slugTouched: false,
    description: metric.description,
    scorerType,
    outputType,
    messages: scorerType === 'builtin' ? emptyDraft.messages : messages,
    useCot: !!metric.useCot,
    choiceScores:
      metric.choiceScores && metric.choiceScores.length > 0
        ? metric.choiceScores.map((c) => ({
            choice: c.choice,
            score: String(c.score),
          }))
        : emptyDraft.choiceScores,
  }
}

// The runner also accepts these abbreviated names on older scorers.
function editorType(type: string): ScorerType {
  if (type === 'js') return 'javascript'
  if (type === 'ts') return 'typescript'
  return type as ScorerType
}

function draftFromConfig(cfg: ScoreConfig): Draft {
  const dagDraft = decodeDagDefinition(cfg.dagDefinition)
  const scorerType =
    editorType(cfg.scorerType) ||
    (cfg.dataType.toLowerCase().startsWith('builtin_')
      ? 'builtin'
      : dagDraft
        ? 'dag'
        : cfg.scorerCode
          ? editorType(cfg.scorerLanguage) || 'typescript'
          : cfg.evalPrompt ||
              cfg.messages.length ||
              cfg.dataType === 'LLM_JUDGE'
            ? 'llm_judge'
            : 'manual')
  const outputType =
    (cfg.outputType as OutputType) ||
    (scorerType === 'manual'
      ? (cfg.dataType.toLowerCase() as OutputType)
      : 'numeric')
  return {
    ...emptyDraft,
    dag: dagDraft ?? starterDagDraft(),
    name: cfg.name,
    slug: cfg.slug || slugify(cfg.name),
    slugTouched: true,
    description: cfg.description || '',
    scorerType,
    outputType,
    messages:
      cfg.messages && cfg.messages.length > 0
        ? cfg.messages.map((m) => ({
            role: m.role || 'user',
            content: m.content,
          }))
        : [
            {
              role: 'user',
              content: scorerType === 'llm_judge' ? cfg.evalPrompt || '' : '',
            },
          ],
    evalModel: cfg.evalModel || '',
    temperature:
      cfg.modelParams?.temperature != null
        ? String(cfg.modelParams.temperature)
        : '',
    topP: cfg.modelParams?.topP != null ? String(cfg.modelParams.topP) : '',
    maxTokens:
      cfg.modelParams?.maxTokens != null
        ? String(cfg.modelParams.maxTokens)
        : '',
    choiceScores:
      cfg.choiceScores && cfg.choiceScores.length > 0
        ? cfg.choiceScores.map((c) => ({
            choice: c.choice,
            score: String(c.score),
          }))
        : emptyDraft.choiceScores,
    useCot: !!cfg.useCot,
    passThreshold: cfg.passThreshold != null ? String(cfg.passThreshold) : '',
    minValue: cfg.minValue != null ? String(cfg.minValue) : '',
    maxValue: cfg.maxValue != null ? String(cfg.maxValue) : '',
    codeDrafts: isCodeType(scorerType)
      ? { [scorerType]: cfg.scorerCode || '' }
      : {},
    categories: Object.values(cfg.categories ?? {})
      .filter((v) => typeof v === 'string')
      .join('\n'),
    check:
      scorerType === 'builtin' ? cfg.dataType.toLowerCase() : emptyDraft.check,
    params: scorerType === 'builtin' ? readBuiltinParams(cfg.evalPrompt) : {},
  }
}

// ── Section shell ──────────────────────────────────────────────────────────
function Section({
  title,
  sub,
  action,
  children,
}: {
  title: string
  sub?: string
  action?: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <section className="es-raised rounded-[10px]">
      <div className="flex items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-3">
        <div className="min-w-0">
          <h3 className="text-[13px] font-medium text-brand-main-50">
            {title}
          </h3>
          {sub && <p className="mt-0.5 text-xs text-brand-main-400">{sub}</p>}
        </div>
        {action}
      </div>
      <div className="flex flex-col gap-4 p-4">{children}</div>
    </section>
  )
}

export function ScoreConfigEditorPage({
  configId,
  history,
}: {
  configId?: string
  history?: 'run' | 'traffic' | 'review'
}) {
  const navigate = useNavigate()
  const isEdit = !!configId
  const { can } = usePermissions()
  const canSave = can(isEdit ? 'resource:edit' : 'resource:create')
  const createMutation = useCreateScoreConfig()
  const updateMutation = useUpdateScoreConfig()
  const mutation = isEdit ? updateMutation : createMutation
  const { data: builtinMetrics, isLoading: metricsLoading } =
    useBuiltinMetrics()
  const { data: configs, error: loadError, refetch } = useScoreConfigs()
  const checks = (builtinMetrics ?? []).filter(
    (m) => m.scorerType === 'builtin',
  )
  const existing = useMemo(
    () =>
      configId ? (configs ?? []).find((c) => c.id === configId) : undefined,
    [configs, configId],
  )

  const [draft, setDraft] = useState<Draft>({ ...emptyDraft })
  const [hydrated, setHydrated] = useState(false)

  useEffect(() => {
    if (isEdit && existing && !hydrated) {
      setDraft(draftFromConfig(existing))
      setHydrated(true)
    }
  }, [isEdit, existing, hydrated])

  // DAG inspector state: the traversed path from the latest test run. Any
  // graph edit invalidates the highlight.
  const [dagPath, setDagPath] = useState<DagPath | null>(null)
  useEffect(() => {
    setDagPath(null)
  }, [draft])
  const dagNodeIds = useMemo(
    () => new Set(draft.dag.nodes.map((n) => n.id)),
    [draft.dag],
  )
  // True when the SAVED config is a DAG scorer: switching away must clear the
  // persisted dag_definition or the runner would keep dispatching to it.
  const hadDagDefinition = useMemo(
    () => decodeDagDefinition(existing?.dagDefinition) != null,
    [existing],
  )
  const dagErrors = useMemo(
    () => (draft.scorerType === 'dag' ? validateDagDraft(draft.dag) : []),
    [draft.scorerType, draft.dag],
  )

  const update = <K extends keyof Draft>(key: K, value: Draft[K]) =>
    setDraft((cur) => ({ ...cur, [key]: value }))

  const setName = (name: string) =>
    setDraft((cur) => ({
      ...cur,
      name,
      slug: cur.slugTouched ? cur.slug : slugify(name),
    }))

  // Drafts stay local to this editor. Only send the selected language.
  const language = isCodeType(draft.scorerType) ? draft.scorerType : undefined
  const code = language
    ? (draft.codeDrafts[language] ?? codeExamples[language])
    : undefined
  const setCode = (language: CodeLanguage, value: string) =>
    setDraft((cur) => ({
      ...cur,
      codeDrafts: { ...cur.codeDrafts, [language]: value },
    }))
  const buildParams = (): Omit<CreateScoreConfigParams, 'tenantId'> => {
    if (language && !code?.trim())
      throw new Error('Add code or use the example before testing or saving.')
    if (dagErrors.length) throw new Error(dagErrors[0])
    const categories = draft.categories
      .split('\n')
      .map((c) => c.trim())
      .filter(Boolean)
    if (
      draft.scorerType === 'manual' &&
      draft.outputType === 'categorical' &&
      (categories.length < 2 || new Set(categories).size !== categories.length)
    ) {
      throw new Error('Enter at least two distinct review labels.')
    }
    if (
      draft.scorerType === 'llm_judge' &&
      draft.outputType === 'choice' &&
      draft.choiceScores.some((c) => c.choice.trim() && !c.score.trim())
    ) {
      throw new Error('Enter a numeric score for each choice.')
    }
    const messages = draft.messages
      .filter((m) => m.content.trim() !== '')
      .map((m) => ({ role: m.role, content: m.content }))
    const modelParams =
      draft.temperature || draft.topP || draft.maxTokens
        ? {
            temperature: draft.temperature
              ? Number(draft.temperature)
              : undefined,
            topP: draft.topP ? Number(draft.topP) : undefined,
            maxTokens: draft.maxTokens ? Number(draft.maxTokens) : undefined,
          }
        : undefined
    const choiceScores =
      draft.scorerType === 'llm_judge' && draft.outputType === 'choice'
        ? draft.choiceScores
            .filter((c) => c.choice.trim() !== '')
            .map((c) => ({
              choice: c.choice.trim(),
              score: Number(c.score) || 0,
            }))
        : undefined
    return {
      name: draft.name.trim(),
      categories:
        draft.scorerType === 'manual' && draft.outputType === 'categorical'
          ? categories
          : undefined,
      evalPrompt:
        draft.scorerType === 'builtin'
          ? encodeBuiltinParams(draft.check, draft.params)
          : undefined,
      dataType: dataTypeFor(draft),
      slug: draft.slug || undefined,
      scorerType: draft.scorerType,
      outputType:
        isCodeType(draft.scorerType) || draft.scorerType === 'dag'
          ? 'numeric'
          : draft.scorerType === 'builtin'
            ? checks.find((m) => m.dataType.toLowerCase() === draft.check)
                ?.outputType || draft.outputType
            : draft.outputType,
      description: draft.description || undefined,
      minValue:
        draft.scorerType === 'manual' &&
        draft.outputType === 'numeric' &&
        draft.minValue
          ? Number(draft.minValue)
          : undefined,
      maxValue:
        draft.scorerType === 'manual' &&
        draft.outputType === 'numeric' &&
        draft.maxValue
          ? Number(draft.maxValue)
          : undefined,
      messages: draft.scorerType === 'llm_judge' ? messages : undefined,
      evalModel:
        draft.scorerType === 'llm_judge' || draft.scorerType === 'dag'
          ? draft.evalModel || undefined
          : undefined,
      modelParams:
        draft.scorerType === 'llm_judge' || draft.scorerType === 'dag'
          ? modelParams
          : undefined,
      dagDefinition:
        draft.scorerType === 'dag'
          ? encodeDagDefinition(draft.dag)
          : hadDagDefinition
            ? clearedDagDefinition()
            : undefined,
      choiceScores,
      useCot:
        draft.scorerType === 'llm_judge' && draft.outputType === 'choice'
          ? draft.useCot
          : undefined,
      passThreshold:
        draft.scorerType !== 'manual' &&
        draft.outputType !== 'categorical' &&
        draft.passThreshold
          ? Number(draft.passThreshold)
          : undefined,
      scorerCode: code,
      scorerLanguage: language,
      useSandbox: !!language,
    }
  }

  const handleSubmit = async (event: React.FormEvent) => {
    event.preventDefault()
    if (!canSave || mutation.isPending || !draft.name.trim()) return
    try {
      const params = buildParams()
      if (isEdit && configId) {
        await updateMutation.mutateAsync({
          id: configId,
          ...params,
          replaceDefinition: true,
        })
        toast.success('Scorer updated')
        void navigate({ to: '/evaluations/score-configs' })
      } else {
        const res = (await createMutation.mutateAsync(params)) as {
          scoreConfig?: { id?: string }
        }
        toast.success('Scorer created')
        const newId = res?.scoreConfig?.id
        // Land on the edit page so live testing is immediately available.
        if (newId) {
          void navigate({
            to: '/evaluations/score-configs/$configId',
            params: { configId: newId },
          })
        } else {
          void navigate({ to: '/evaluations/score-configs' })
        }
      }
    } catch (error) {
      toast.error(
        error instanceof Error ? error.message : 'Could not save the scorer',
      )
    }
  }

  const isBuiltin = draft.scorerType === 'builtin'
  const isJudge = draft.scorerType === 'llm_judge'
  const isDag = draft.scorerType === 'dag'
  const isChoice = isJudge && draft.outputType === 'choice'
  const isManual = draft.scorerType === 'manual'

  const handleTestResult = (scores: ScoreMap) => {
    if (!isDag) return
    const reason = scores[`${draft.name.trim() || 'Draft'}_reason`]
    setDagPath(
      typeof reason === 'string' ? parseDagPath(reason, dagNodeIds) : null,
    )
  }
  const renderDagReason = (reason: string) => {
    const path = parseDagPath(reason, dagNodeIds)
    return path ? (
      <DagPathBreadcrumb path={path} />
    ) : (
      <p className="text-xs leading-relaxed text-brand-main-200">{reason}</p>
    )
  }

  // G-Eval lock: write the generated steps into the judge messages. Fill the
  // trailing empty user turn if there is one, else append a new user turn.
  const lockGeneratedPrompt = (text: string) =>
    setDraft((cur) => {
      const messages = [...cur.messages]
      const last = messages[messages.length - 1]
      if (last && last.role === 'user' && last.content.trim() === '') {
        messages[messages.length - 1] = { ...last, content: text }
      } else {
        messages.push({ role: 'user', content: text })
      }
      return { ...cur, messages }
    })

  // The page's one row: back to Scorers, the scorer, Cancel and save.
  // The save sits outside the form in the DOM, so it submits through the ref.
  const [screen, setScreen] = useState<'edit' | 'activity'>(
    history ? 'activity' : 'edit',
  )
  const formRef = useRef<HTMLFormElement>(null)
  const saveLabel = mutation.isPending
    ? isEdit
      ? 'Saving...'
      : 'Creating...'
    : isEdit
      ? 'Save scorer'
      : 'Create scorer'
  const toolbar = (
    <PageToolbar>
      <div className="min-w-0 flex-1 basis-0">
        <DetailHeading
          backTo="/evaluations/score-configs"
          backLabel="Scorers"
          title={
            draft.name || existing?.name || (isEdit ? 'Scorer' : 'New scorer')
          }
          meta={
            draft.slug && draft.slug !== draft.name ? draft.slug : undefined
          }
        />
      </div>
      {existing && (
        <PageViews<'edit' | 'activity'>
          label="Scorer view"
          value={screen}
          onChange={setScreen}
          tabs={[
            { key: 'edit', label: 'Definition' },
            { key: 'activity', label: 'History' },
          ]}
        />
      )}
      {screen === 'edit' && (
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={() => void navigate({ to: '/evaluations/score-configs' })}
          disabled={mutation.isPending}
        >
          Cancel
        </button>
      )}
      {screen === 'edit' && canSave && (!isEdit || hydrated) && (
        <PrimaryAction
          label={saveLabel}
          icon={<Check aria-hidden />}
          className="h-7"
          disabled={mutation.isPending || !draft.name.trim()}
          onClick={() => formRef.current?.requestSubmit()}
        />
      )}
    </PageToolbar>
  )

  // In edit mode, never render the form against emptyDraft: that would let a
  // Save clobber the config with blank values. Wait for hydration; if the
  // config isn't in the list at all, say so instead of showing a blank form.
  if (isEdit && !hydrated) {
    return (
      <div className="flex h-full w-full flex-col overflow-y-auto scrollbar-macos">
        {toolbar}
        {loadError ? (
          <ListEmpty icon={Hash} title="Could not load scorer">
            <button
              type="button"
              className={QUIET_BUTTON}
              onClick={() => void refetch()}
            >
              Try again
            </button>
          </ListEmpty>
        ) : configs && !existing ? (
          <ListEmpty icon={Hash} title="Scorer not found">
            This scorer does not exist or has been deleted.
          </ListEmpty>
        ) : (
          // Shaped like the form's first sections; only the fields are placeholders.
          <div
            role="status"
            aria-label="Loading scorer"
            className="mx-auto flex w-full max-w-3xl flex-col gap-4 px-5 py-5"
          >
            {[3, 4].map((rows, i) => (
              <div key={i} className="es-raised rounded-[10px]">
                <div className="border-b border-[var(--es-edge)] px-4 py-3">
                  <SkelBlock className="h-3 w-24" />
                </div>
                <SkelRows
                  count={rows}
                  label="Loading fields"
                  lead="none"
                  lines={2}
                  bare
                  className="p-4"
                />
              </div>
            ))}
          </div>
        )}
      </div>
    )
  }

  if (screen === 'activity' && existing)
    return (
      <div className="flex h-full min-w-0 flex-col">
        {toolbar}
        <ScorerHistory scorer={existing} initialSource={history} />
      </div>
    )
  return (
    <form
      ref={formRef}
      onSubmit={handleSubmit}
      className="flex h-full w-full flex-col"
    >
      {toolbar}
      {/* Save lives in the shell row, outside this form. This hidden submit
          keeps Enter in a field saving the scorer, as it did before. */}
      <button
        type="submit"
        tabIndex={-1}
        aria-hidden
        className="sr-only"
        disabled={mutation.isPending}
      />

      <div className="flex min-h-0 flex-1 max-lg:flex-col max-lg:overflow-y-auto">
        {/* LEFT: definition */}
        <div className="min-w-0 lg:flex-1 lg:overflow-y-auto scrollbar-macos max-lg:shrink-0">
          <div className="mx-auto flex w-full max-w-6xl flex-col gap-4 px-5 py-5">
            {mutation.error && (
              <div className={evaluationErrorClass}>
                {(mutation.error as Error).message}
              </div>
            )}

            {existing && existing.uses.length > 0 && (
              <div className="flex flex-wrap items-center gap-2 text-xs text-brand-main-300">
                Used by{' '}
                {existing.uses.map((use) =>
                  use.kind === 'live' ? (
                    <Link
                      key={use.id}
                      className="underline underline-offset-2"
                      to="/evaluations/online-evals"
                      search={{ rule: use.id }}
                    >
                      {use.name}
                    </Link>
                  ) : (
                    <Link
                      key={use.id}
                      className="underline underline-offset-2"
                      to="/evaluations/$evaluationId"
                      params={{ evaluationId: use.id }}
                    >
                      {use.name}
                    </Link>
                  ),
                )}
              </div>
            )}
            <Section
              title="Scorer type"
              sub="Choose how this scorer grades a response."
            >
              <Segmented
                label="Scorer type"
                value={draft.scorerType}
                options={TYPE_OPTIONS}
                onChange={(type) =>
                  setDraft((cur) => ({
                    ...cur,
                    scorerType: type,
                    outputType:
                      type === 'builtin'
                        ? ((checks.find(
                            (m) => m.dataType.toLowerCase() === cur.check,
                          )?.outputType || 'boolean') as OutputType)
                        : type === 'llm_judge'
                          ? cur.outputType
                          : 'numeric',
                  }))
                }
              />
              {isJudge && (
                <div className="space-y-2">
                  <span className="block text-xs text-brand-main-300">
                    Start from a template
                  </span>
                  {metricsLoading ? (
                    <div
                      role="status"
                      aria-label="Loading templates"
                      className="flex flex-wrap gap-1.5"
                    >
                      {['w-28', 'w-24', 'w-32', 'w-20'].map((w) => (
                        <SkelBlock key={w} className={`h-7 rounded-md ${w}`} />
                      ))}
                    </div>
                  ) : (
                    templateGroups(
                      (builtinMetrics ?? []).filter(
                        (m) => m.scorerType === 'llm_judge',
                      ),
                    ).map(([category, metrics]) => (
                      <div
                        key={category}
                        className="flex min-w-0 items-start gap-3"
                      >
                        <span className="w-16 shrink-0 pt-1 text-xs text-brand-main-300">
                          {category}
                        </span>
                        <div className="flex min-w-0 flex-1 flex-wrap gap-1.5">
                          {metrics.map((metric) => (
                            <button
                              key={metric.key}
                              type="button"
                              title={metric.description || undefined}
                              onClick={() => {
                                setDraft((cur) => ({
                                  ...draftFromMetric(metric),
                                  ...(isEdit
                                    ? {
                                        name: cur.name,
                                        slug: cur.slug,
                                        slugTouched: true,
                                      }
                                    : {}),
                                  evalModel: cur.evalModel,
                                }))
                                setHydrated(true)
                              }}
                              className="rounded-md bg-[var(--es-control-bg)] px-2.5 py-1 text-xs text-brand-main-50 outline-none shadow-[inset_0_0_0_0.5px_var(--es-edge)] transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                            >
                              {metric.name}
                            </button>
                          ))}
                        </div>
                      </div>
                    ))
                  )}
                </div>
              )}
              {isBuiltin && (
                <BuiltinSettings
                  metrics={checks}
                  value={draft.check}
                  params={draft.params}
                  onChange={(params) => update('params', params)}
                  onSelect={(metric) =>
                    setDraft((cur) => ({
                      ...cur,
                      check: metric.dataType.toLowerCase(),
                      params: {},
                      outputType: metric.outputType as OutputType,
                      ...(!cur.name ||
                      (!isEdit && checks.some((m) => m.name === cur.name))
                        ? { name: metric.name, slug: slugify(metric.name) }
                        : {}),
                    }))
                  }
                />
              )}
            </Section>

            <Section title="Definition">
              <div className="grid grid-cols-2 gap-3">
                <EvaluationField label="Name" htmlFor="sc-name">
                  <Input
                    id="sc-name"
                    placeholder="Factuality"
                    value={draft.name}
                    onChange={(e) => setName(e.target.value)}
                    required
                    className={evaluationInputClass}
                  />
                </EvaluationField>
                <EvaluationField label="Slug" htmlFor="sc-slug">
                  <Input
                    id="sc-slug"
                    placeholder="factuality"
                    value={draft.slug}
                    onChange={(e) => {
                      update('slug', slugify(e.target.value))
                      update('slugTouched', true)
                    }}
                    className={`${evaluationInputClass} font-mono`}
                  />
                </EvaluationField>
              </div>
              <EvaluationField label="Description" htmlFor="sc-desc">
                <Input
                  id="sc-desc"
                  placeholder="What does this score measure?"
                  value={draft.description}
                  onChange={(e) => update('description', e.target.value)}
                  className={evaluationInputClass}
                />
              </EvaluationField>
              {(isJudge || isDag) && (
                <EvaluationField label="Judge model">
                  <div className="flex items-center gap-2">
                    <div className="min-w-0 flex-1">
                      <ModelPicker
                        value={draft.evalModel}
                        onChange={(m) => update('evalModel', m)}
                        placeholder="Default eval model"
                      />
                    </div>
                    <Popover>
                      <PopoverTrigger asChild>
                        <Button type="button" variant="outline" size="sm">
                          <SlidersHorizontal className="h-3.5 w-3.5" />
                          Params
                        </Button>
                      </PopoverTrigger>
                      <PopoverContent align="end" className="w-64">
                        <div className="space-y-3">
                          <p className="text-xs font-medium text-brand-main-50">
                            Model parameters
                          </p>
                          <ParamRow
                            label="Temperature"
                            value={draft.temperature}
                            step="0.1"
                            onChange={(v) => update('temperature', v)}
                          />
                          <ParamRow
                            label="Top P"
                            value={draft.topP}
                            step="0.1"
                            onChange={(v) => update('topP', v)}
                          />
                          <ParamRow
                            label="Max tokens"
                            value={draft.maxTokens}
                            step="1"
                            onChange={(v) => update('maxTokens', v)}
                          />
                        </div>
                      </PopoverContent>
                    </Popover>
                  </div>
                </EvaluationField>
              )}
            </Section>

            {isJudge && (
              <Section title="Judge prompt">
                <MessagesEditor
                  messages={draft.messages}
                  onChange={(messages) => update('messages', messages)}
                />
                <GEvalRamp onLock={lockGeneratedPrompt} />
              </Section>
            )}

            {isDag && (
              <Section
                title="Decision graph"
                sub="Route each answer to a verdict that assigns a score."
              >
                {dagErrors.length > 0 && (
                  <ul className="space-y-1 rounded border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning">
                    {dagErrors.map((e, i) => (
                      <li key={i}>{e}</li>
                    ))}
                  </ul>
                )}
                <DagScorerEditor
                  value={draft.dag}
                  onChange={(dag) => update('dag', dag)}
                  path={dagPath}
                />
              </Section>
            )}

            {language && code !== undefined && (
              <Section
                title="Scorer code"
                sub="Read one JSON object from stdin. Print JSON with a numeric score and an optional reason."
                action={
                  !code.trim() && (
                    <button
                      type="button"
                      className={QUIET_BUTTON}
                      onClick={() => setCode(language, codeExamples[language])}
                    >
                      Use example
                    </button>
                  )
                }
              >
                <CodeEditor
                  key={language}
                  value={code}
                  onChange={(v) => setCode(language, v)}
                  language={language}
                  height="320px"
                />
                <p className="text-xs text-brand-main-400">
                  Each row includes <code>input</code>, <code>output</code>,{' '}
                  <code>expected_output</code>, <code>context</code> and{' '}
                  <code>metadata</code>.
                </p>
              </Section>
            )}

            {isJudge && (
              <Section
                title="Output"
                sub="Structured, so the judge can't return an invalid score"
              >
                <div>
                  <span className="mb-1.5 block text-xs text-brand-main-400">
                    Score type
                  </span>
                  <div className="grid grid-cols-2 gap-2 sm:grid-cols-4">
                    {JUDGE_OUTPUTS.map((o) => (
                      // An option card: picking one is a choice, so it keeps its own element.
                      <button
                        key={o.value}
                        type="button"
                        aria-pressed={draft.outputType === o.value}
                        onClick={() => update('outputType', o.value)}
                        className={`rounded-lg px-3 py-2 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] ${
                          draft.outputType === o.value
                            ? 'bg-[var(--es-press)] shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                            : 'bg-[var(--es-control-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)] hover:bg-[var(--es-hover)]'
                        }`}
                      >
                        <div className="text-xs font-medium text-brand-main-50">
                          {o.label}
                        </div>
                        <div className="text-[11px] text-brand-main-400">
                          {o.hint}
                        </div>
                      </button>
                    ))}
                  </div>
                </div>

                {isChoice && (
                  <ChoiceScoresTable
                    choices={draft.choiceScores}
                    onChange={(choiceScores) =>
                      update('choiceScores', choiceScores)
                    }
                  />
                )}

                {isChoice && (
                  <ToggleRow
                    checked={draft.useCot}
                    onChange={(v) => update('useCot', v)}
                    label="Use chain of thought (CoT)"
                    hint="Ask the judge to reason step by step before choosing. Reasoning is captured with the score."
                  />
                )}

                {draft.outputType !== 'categorical' && (
                  <PassThreshold
                    value={draft.passThreshold}
                    onChange={(v) => update('passThreshold', v)}
                  />
                )}
              </Section>
            )}

            {isManual && (
              <Section title="Output">
                <EvaluationField label="Output type">
                  <Select
                    value={draft.outputType}
                    onValueChange={(v) => update('outputType', v as OutputType)}
                  >
                    <SelectTrigger className={evaluationSelectTriggerClass}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent className={evaluationSelectContentClass}>
                      <SelectItem value="numeric">Numeric</SelectItem>
                      <SelectItem value="boolean">Boolean</SelectItem>
                      <SelectItem value="categorical">Categorical</SelectItem>
                    </SelectContent>
                  </Select>
                </EvaluationField>
                {draft.outputType === 'categorical' && (
                  <EvaluationField
                    label="Review labels, one per line"
                    htmlFor="sc-labels"
                  >
                    <textarea
                      id="sc-labels"
                      className={`${evaluationInputClass} min-h-24 resize-y`}
                      value={draft.categories}
                      placeholder={'Accurate\nIncomplete\nIncorrect'}
                      onChange={(event) =>
                        update('categories', event.target.value)
                      }
                    />
                  </EvaluationField>
                )}
                {draft.outputType === 'numeric' && (
                  <div className="grid grid-cols-2 gap-3">
                    <EvaluationField label="Min value" htmlFor="sc-min">
                      <Input
                        id="sc-min"
                        type="number"
                        placeholder="0"
                        value={draft.minValue}
                        onChange={(e) => update('minValue', e.target.value)}
                        className={evaluationInputClass}
                      />
                    </EvaluationField>
                    <EvaluationField label="Max value" htmlFor="sc-max">
                      <Input
                        id="sc-max"
                        type="number"
                        placeholder="1"
                        value={draft.maxValue}
                        onChange={(e) => update('maxValue', e.target.value)}
                        className={evaluationInputClass}
                      />
                    </EvaluationField>
                  </div>
                )}
              </Section>
            )}

            {(language || isBuiltin) && (
              <Section
                title="Output"
                sub={
                  language
                    ? 'Code runs in an isolated sandbox without network access.'
                    : 'Set an optional threshold for individual scores.'
                }
              >
                <PassThreshold
                  value={draft.passThreshold}
                  onChange={(v) => update('passThreshold', v)}
                />
              </Section>
            )}

            {isDag && (
              <Section
                title="Output"
                sub="The verdict leaf's score is the metric value (0 to 1)"
              >
                <PassThreshold
                  value={draft.passThreshold}
                  onChange={(v) => update('passThreshold', v)}
                />
              </Section>
            )}
          </div>
        </div>

        {/* RIGHT: live test */}
        <ScorerTestPanel
          draft={draft}
          buildParams={buildParams}
          canTest={canSave}
          scorerName={draft.name.trim() || 'Draft'}
          passThreshold={
            draft.passThreshold ? Number(draft.passThreshold) : undefined
          }
          choices={draft.choiceScores}
          isChoice={isChoice}
          onResult={isDag ? handleTestResult : undefined}
          renderReason={isDag ? renderDagReason : undefined}
        />
      </div>
    </form>
  )
}

// ── Live test panel ─────────────────────────────────────────────────────────
function ScorerTestPanel({
  draft,
  buildParams,
  canTest,
  scorerName,
  passThreshold,
  choices,
  isChoice,
  onResult,
  renderReason,
}: {
  draft: Draft
  canTest: boolean
  buildParams: () => Omit<CreateScoreConfigParams, 'tenantId'>
  scorerName: string
  passThreshold?: number
  choices: ChoiceDraft[]
  isChoice: boolean
  onResult?: (scores: ScoreMap) => void
  /** Custom rendering for the result reason (e.g. the DAG path breadcrumb). */
  renderReason?: (reason: string) => React.ReactNode
}) {
  const [input, setInput] = useState('')
  const [output, setOutput] = useState('')
  const [expected, setExpected] = useState('')
  const [running, setRunning] = useState(false)
  const [result, setResult] = useState<ScoreMap | null>(null)
  const [error, setError] = useState<string | null>(null)

  const activeTest = useRef<AbortController | null>(null)
  useEffect(() => {
    setError(null)
    setResult(null)
    setRunning(false)
    return () => activeTest.current?.abort()
  }, [draft, input, output, expected])

  const parse = (s: string): unknown => {
    const t = s.trim()
    if (!t) return undefined
    try {
      return JSON.parse(t)
    } catch {
      return s
    }
  }

  const run = async () => {
    activeTest.current?.abort()
    const request = new AbortController()
    activeTest.current = request
    setResult(null)
    setRunning(true)
    setError(null)
    try {
      const scores = await scoreOutput({
        input: parse(input),
        output: parse(output) ?? '',
        expectedOutput: parse(expected),
        scorerConfigIds: [],
        draft: { ...buildParams(), name: scorerName },
        signal: request.signal,
      })
      if (request.signal.aborted) return
      if (!(scorerName in scores) && !(`${scorerName}_error` in scores))
        throw new Error('The scorer returned no result.')
      setResult(scores)
      onResult?.(scores)
    } catch (e) {
      if (!request.signal.aborted)
        setError((e as Error).message || 'Test run failed')
    } finally {
      if (!request.signal.aborted) setRunning(false)
    }
  }

  const rawScore = result ? result[scorerName] : undefined
  const scoreNum = typeof rawScore === 'number' ? rawScore : Number(rawScore)
  const hasScore = result != null && rawScore != null && !Number.isNaN(scoreNum)
  const reason = result?.[`${scorerName}_reason`] as string | undefined
  const runErr = result?.[`${scorerName}_error`] as string | undefined
  const passes =
    passThreshold != null && hasScore ? scoreNum >= passThreshold : undefined

  return (
    <aside className="flex w-full lg:w-[min(38%,400px)] shrink-0 flex-col lg:border-l max-lg:border-t border-[var(--es-edge)]">
      <div className="flex shrink-0 items-center justify-between border-b border-[var(--es-edge)] px-4 py-3">
        <h3 className="flex items-center gap-2 text-[13px] font-medium text-brand-main-50">
          <FlaskConical className="h-3.5 w-3.5 text-brand-main-400" />
          {draft.scorerType === 'manual' ? 'Review preview' : 'Test draft'}
        </h3>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4 scrollbar-macos">
        {draft.scorerType === 'manual' ? (
          <div className="rounded-lg border border-dashed border-[var(--es-edge-strong)] p-4 text-center text-xs leading-relaxed text-brand-main-400">
            Reviewers grade each example{' '}
            {draft.outputType === 'boolean'
              ? 'with Pass or Fail'
              : draft.outputType === 'numeric'
                ? `on a numeric scale (${draft.minValue || 'no minimum'} to ${draft.maxValue || 'no maximum'})`
                : 'using one label'}
            .
            {draft.outputType === 'categorical' && (
              <p className="mt-2 whitespace-pre-line text-brand-main-100">
                {draft.categories}
              </p>
            )}
          </div>
        ) : (
          <>
            <p className="text-xs leading-relaxed text-brand-main-400">
              Try your current settings without saving.{' '}
              {draft.scorerType === 'builtin'
                ? 'This check runs without a model.'
                : 'Running a test can incur usage charges.'}
            </p>
            <TestInput
              label="Input"
              value={input}
              onChange={setInput}
              placeholder="What is the capital of Australia?"
            />
            <TestInput
              label="Output"
              value={output}
              onChange={setOutput}
              placeholder="The capital is Canberra."
            />
            <TestInput
              label="Expected"
              value={expected}
              onChange={setExpected}
              placeholder="Canberra"
            />
            <Button
              type="button"
              onClick={run}
              disabled={!canTest || running || !output.trim()}
              className="w-full"
            >
              <Play className="h-3.5 w-3.5" />
              {running ? 'Scoring...' : 'Test scorer'}
            </Button>

            {error && (
              <div className="rounded border border-danger-border bg-danger-surface px-3 py-2 text-xs text-danger">
                {error}
              </div>
            )}

            {runErr && (
              <div className="rounded border border-warning-border bg-warning-surface px-3 py-2 text-xs text-warning">
                {runErr}
              </div>
            )}

            {result && !runErr && (
              <div className="es-raised overflow-hidden rounded-[10px]">
                <div className="flex items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-3">
                  <div className="flex items-center gap-3">
                    <span
                      className={`font-mono text-lg font-bold tabular-nums ${
                        passes === false || rawScore === false
                          ? 'text-danger'
                          : 'text-success'
                      }`}
                    >
                      {typeof rawScore === 'boolean'
                        ? rawScore
                          ? 'Pass'
                          : 'Fail'
                        : hasScore
                          ? scoreNum.toFixed(2)
                          : String(rawScore)}
                    </span>
                    <span className="text-[11px] text-brand-main-400">
                      {scorerName || 'score'}
                    </span>
                  </div>
                  {passes != null && (
                    <span
                      className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${
                        passes
                          ? 'bg-success-surface-strong text-success'
                          : 'bg-danger-surface-strong text-danger'
                      }`}
                    >
                      {passes ? 'Pass' : 'Fail'} ≥ {passThreshold?.toFixed(2)}
                    </span>
                  )}
                </div>
                <div className="flex flex-col gap-3 p-4">
                  {reason && (
                    <div>
                      <span className="mb-1 block text-xs text-brand-main-400">
                        {renderReason ? 'Path taken' : 'Reasoning'}
                      </span>
                      {renderReason ? (
                        renderReason(reason)
                      ) : (
                        <p className="text-xs leading-relaxed text-brand-main-200">
                          {reason}
                        </p>
                      )}
                    </div>
                  )}
                  {isChoice && choices.length > 0 && (
                    <div className="flex flex-wrap gap-1.5">
                      {choices
                        .filter((c) => c.choice.trim() !== '')
                        .map((c) => {
                          const picked =
                            hasScore && Number(c.score) === scoreNum
                          return (
                            <span
                              key={c.choice}
                              className={`rounded border px-2 py-0.5 font-mono text-[10.5px] ${
                                picked
                                  ? 'border-success-solid bg-success-surface text-success'
                                  : 'border-[var(--es-edge)] text-brand-main-400'
                              }`}
                            >
                              {c.choice} · {c.score}
                            </span>
                          )
                        })}
                    </div>
                  )}
                </div>
              </div>
            )}
          </>
        )}

        {draft.scorerType === 'llm_judge' && (
          <p className="mt-auto pt-2 text-[11px] leading-relaxed text-brand-main-450">
            Template variables:{' '}
            {['input', 'output', 'expected_output', 'context', 'metadata'].map(
              (name) => (
                <code
                  key={name}
                  className={`${templateVariableClass} mr-1 inline-block px-1`}
                >
                  {`{{${name}}}`}
                </code>
              ),
            )}
          </p>
        )}
      </div>
    </aside>
  )
}

function TestInput({
  label,
  value,
  onChange,
  placeholder,
}: {
  label: string
  value: string
  onChange: (v: string) => void
  placeholder?: string
}) {
  return (
    <label className="block space-y-1.5">
      <span className="block text-xs text-brand-main-300">{label}</span>
      <textarea
        value={value}
        placeholder={placeholder}
        onChange={(e) => onChange(e.target.value)}
        rows={3}
        spellCheck={false}
        className="block min-h-20 w-full resize-y rounded-md border border-[var(--es-edge-strong)] bg-[var(--es-control-bg)] px-3 py-2 text-[13px] leading-5 text-brand-main-100 placeholder:text-brand-main-400 focus-visible:outline-[var(--es-focus)]"
      />
    </label>
  )
}

function ToggleRow({
  checked,
  onChange,
  label,
  hint,
}: {
  checked: boolean
  onChange: (v: boolean) => void
  label: string
  hint?: string
}) {
  return (
    <div className="flex items-center justify-between gap-3 rounded-lg bg-[var(--es-control-bg)] px-3 py-2.5 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
      <div className="min-w-0">
        <div className="text-sm text-brand-main-50">{label}</div>
        {hint && <div className="text-xs text-brand-main-400">{hint}</div>}
      </div>
      <Switch checked={checked} onCheckedChange={onChange} />
    </div>
  )
}

function PassThreshold({
  value,
  onChange,
}: {
  value: string
  onChange: (v: string) => void
}) {
  return (
    <EvaluationField label="Pass threshold" htmlFor="sc-thresh">
      <div className="flex items-center gap-3">
        <input
          id="sc-thresh"
          type="range"
          min="0"
          max="1"
          step="0.05"
          value={value || '0'}
          onChange={(e) => onChange(e.target.value)}
          className="flex-1 accent-brand-main-50"
        />
        <span className="w-10 text-right font-mono text-xs tabular-nums text-brand-main-200">
          {value ? Number(value).toFixed(2) : '-'}
        </span>
      </div>
    </EvaluationField>
  )
}

function MessagesEditor({
  messages,
  onChange,
}: {
  messages: MessageDraft[]
  onChange: (messages: MessageDraft[]) => void
}) {
  const setAt = (i: number, patch: Partial<MessageDraft>) =>
    onChange(messages.map((m, idx) => (idx === i ? { ...m, ...patch } : m)))
  const remove = (i: number) => onChange(messages.filter((_, idx) => idx !== i))
  const add = () => onChange([...messages, { role: 'user', content: '' }])

  return (
    <div className="space-y-2">
      {messages.map((m, i) => (
        <div
          key={i}
          className="rounded-lg bg-[var(--es-control-bg)] p-2 shadow-[inset_0_0_0_0.5px_var(--es-edge)]"
        >
          <div className="mb-1.5 flex items-center justify-between gap-2">
            <Select value={m.role} onValueChange={(v) => setAt(i, { role: v })}>
              <SelectTrigger
                className={`${evaluationSelectTriggerClass} h-7 w-32`}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent className={evaluationSelectContentClass}>
                <SelectItem value="system">System</SelectItem>
                <SelectItem value="user">User</SelectItem>
                <SelectItem value="assistant">Assistant</SelectItem>
              </SelectContent>
            </Select>
            {messages.length > 1 && (
              <QuietIconButton
                label="Remove message"
                icon={<Trash2 className="h-3.5 w-3.5" />}
                onClick={() => remove(i)}
              />
            )}
          </div>
          <MustacheTextarea
            value={m.content}
            onChange={(content) => setAt(i, { content })}
            placeholder={
              'Compare {{output}} to {{expected_output}} for {{input}}...'
            }
            rows={6}
            showVarChips={i === messages.length - 1}
          />
        </div>
      ))}
      <Button type="button" variant="outline" size="sm" onClick={add}>
        <Plus className="h-3.5 w-3.5" />
        Add message
      </Button>
    </div>
  )
}

function ParamRow({
  label,
  value,
  step,
  onChange,
}: {
  label: string
  value: string
  step: string
  onChange: (v: string) => void
}) {
  return (
    <label className="flex items-center justify-between gap-3">
      <span className="text-xs text-brand-main-300">{label}</span>
      <Input
        type="number"
        step={step}
        placeholder="default"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        className={`${evaluationInputClass} h-7 w-24`}
      />
    </label>
  )
}

function ChoiceScoresTable({
  choices,
  onChange,
}: {
  choices: ChoiceDraft[]
  onChange: (choices: ChoiceDraft[]) => void
}) {
  const setAt = (i: number, patch: Partial<ChoiceDraft>) =>
    onChange(choices.map((c, idx) => (idx === i ? { ...c, ...patch } : c)))
  const remove = (i: number) => onChange(choices.filter((_, idx) => idx !== i))
  const add = () => onChange([...choices, { choice: '', score: '0' }])

  return (
    <div>
      <span className="mb-1.5 block text-xs text-brand-main-400">
        Choice scores
      </span>
      <div className="space-y-1.5">
        <div className="flex gap-2 px-1 text-[11px] text-brand-main-450">
          <span className="flex-1">Choice</span>
          <span className="w-24">Score (0-1)</span>
          <span className="w-7" />
        </div>
        {choices.map((c, i) => (
          <div key={i} className="flex items-center gap-2">
            <Input
              value={c.choice}
              onChange={(e) => setAt(i, { choice: e.target.value })}
              placeholder="A"
              className={`${evaluationInputClass} flex-1`}
            />
            <Input
              type="number"
              step="0.1"
              min="0"
              max="1"
              value={c.score}
              onChange={(e) => setAt(i, { score: e.target.value })}
              className={`${evaluationInputClass} w-24 text-right tabular-nums`}
            />
            {choices.length > 1 && (
              <QuietIconButton
                label="Remove choice"
                icon={<Trash2 className="h-3.5 w-3.5" />}
                onClick={() => remove(i)}
              />
            )}
          </div>
        ))}
        <Button type="button" variant="outline" size="sm" onClick={add}>
          <Plus className="h-3.5 w-3.5" />
          Add choice
        </Button>
      </div>
    </div>
  )
}
