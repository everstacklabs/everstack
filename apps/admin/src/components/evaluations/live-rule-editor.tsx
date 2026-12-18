import { useQueryClient } from '@tanstack/react-query'
import { getActiveOrgId } from '@/lib/active-org'
import type { EvaluationDraft } from '@/server/evals'
import { useState } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { Input, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { Check as CheckIcon, X } from 'lucide-react'
import {
  useCreateSamplingEvalRule,
  useEvaluations,
  useUpdateSamplingEvalRule,
} from '@/hooks/evaluations/use-evals'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import type { Evaluation, SamplingEvalRule } from '@/server/evals'
import type { ScoreConfig } from '@/server/datasets'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import {
  DetailHeading,
  PrimaryAction,
  QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import {
  Check,
  FormRow,
  Picker,
  fieldClass,
  fieldHint,
  fieldRow,
} from './definition-fields'
import {
  describeFilters,
  durationLabel,
  filterKeys,
  filterLabels,
  readFilters,
  toFilter,
  trafficScorer,
  type TrafficFilterKey,
} from './traffic'

type Props = {
  rule?: SamplingEvalRule
  from?: Evaluation
  scorer?: string
  task?: string
}
export function LiveRuleEditor(props: Props) {
  const scorers = useScoreConfigs()
  if (scorers.isError)
    return (
      <div role="alert" className="p-4 text-sm">
        Could not load scorers.{' '}
        <button className={QUIET_BUTTON} onClick={() => void scorers.refetch()}>
          Retry
        </button>
      </div>
    )
  if (scorers.isPending) return <SkelRows label="Loading scorers" count={6} />
  return <RuleForm {...props} configs={scorers.data.filter(trafficScorer)} />
}

function RuleForm({
  rule,
  from,
  scorer,
  configs,
  task,
}: Props & { configs: ScoreConfig[] }) {
  const navigate = useNavigate()
  const client = useQueryClient()
  const [draft] = useState(() =>
    task
      ? client.getQueryData<EvaluationDraft>([
          'eval-draft',
          getActiveOrgId(),
          task,
        ])
      : undefined,
  )
  const create = useCreateSamplingEvalRule()
  const update = useUpdateSamplingEvalRule()
  const evaluations = useEvaluations()
  const list = evaluations.data?.pages.flatMap((p) => p.evaluations) ?? []
  if (from && !list.some((e) => e.id === from.id)) list.push(from)
  const [expectedRevision] = useState(rule?.revision)
  const [owner, setOwner] = useState(rule?.evaluationId || from?.id || '')
  const [name, setName] = useState(
    rule?.name ??
      (draft ? `${draft.name} · Live` : from ? `${from.name} · Live` : ''),
  )
  const [description, setDescription] = useState(rule?.description ?? '')
  const [rate, setRate] = useState(
    String(rule ? Number((rule.sampleRate * 100).toPrecision(12)) : 10),
  )
  const [lookback, setLookback] = useState(
    String(rule?.lookbackSeconds ?? 3600),
  )
  const [interval, setIntervalSeconds] = useState(
    String(rule?.intervalSeconds ?? 0),
  )
  const [enabled, setEnabled] = useState(rule?.enabled ?? true)
  const [ids, setIds] = useState(
    () =>
      rule?.scorerConfigIds ??
      draft?.scorerConfigIds ??
      (scorer
        ? [scorer]
        : (from?.scorerConfigIds.filter((id) =>
            configs.some((c) => c.id === id),
          ) ?? [])),
  )
  const [filters, setFilters] = useState(() =>
    readFilters(
      rule?.filterPredicate ?? {
        model: draft?.evalTargetId ?? from?.evalTargetId ?? '',
      },
    ),
  )
  const extraKeys = Object.keys(rule?.filterPredicate ?? {}).filter(
    (k) => !filterKeys.includes(k as TrafficFilterKey),
  )
  const [removeUnknown, setRemoveUnknown] = useState(false)
  const selected = ids.map((id) => configs.find((c) => c.id === id))
  const filter = toFilter(filters)
  const seconds = (s: string) => /^\d+$/.test(s) && Number(s) <= 2147483647
  const invalid =
    task && !draft
      ? 'This draft is no longer in the tab. Reopen the live rule setup from Playground.'
      : rule?.revision !== expectedRevision
        ? 'Another edit was saved. Reopen this rule to load it.'
        : !name.trim()
          ? 'Give this rule a name.'
          : !ids.length
            ? 'Select at least one scorer.'
            : selected.some((c) => !c)
              ? 'Remove any unavailable scorers.'
              : !rate.trim() ||
                  !Number.isFinite(Number(rate)) ||
                  Number(rate) < 0 ||
                  Number(rate) > 100
                ? 'Enter a percentage from 0 to 100.'
                : !seconds(lookback) || !Number(lookback) || !seconds(interval)
                  ? 'Use whole seconds for the interval and a positive lookback.'
                  : Array.isArray(filter.metadata) &&
                      filter.metadata.some((v) => v.indexOf('=') < 1)
                    ? 'Enter metadata as key=value, one per line.'
                    : extraKeys.length && !removeUnknown
                      ? 'Confirm removal of unsupported filters.'
                      : ''
  const saving = update.isPending || create.isPending
  const goBack = () =>
    rule
      ? void navigate({
          to: '/evaluations/online-evals',
          search: { rule: rule.id },
        })
      : from
        ? void navigate({
            to: '/evaluations/$evaluationId',
            params: { evaluationId: from.id },
          })
        : void navigate({ to: '/evaluations/online-evals', search: {} })
  const save = async () => {
    if (invalid || saving) return
    const params = {
      name: name.trim(),
      description: description.trim(),
      evaluationId: owner,
      sampleRate: Number(rate) / 100,
      intervalSeconds: Number(interval),
      lookbackSeconds: Number(lookback),
      scorerConfigIds: ids,
      enabled,
      filterPredicate: filter,
    }
    try {
      const res = rule
        ? await update.mutateAsync({ ...params, id: rule.id, expectedRevision })
        : await create.mutateAsync(params)
      if (!res.rule) throw new Error('No rule was returned.')
      toast.success(rule ? 'Live rule saved' : 'Live rule created')
      void navigate({
        to: '/evaluations/online-evals',
        search: { rule: res.rule.id },
        replace: true,
      })
    } catch (err) {
      toast.error(
        err instanceof Error ? err.message : 'Could not save this rule.',
      )
    }
  }

  function textFilter(key: TrafficFilterKey, placeholder: string) {
    const change = (v: string) => setFilters((prev) => ({ ...prev, [key]: v }))
    return (
      <label key={key} className="block min-w-0 space-y-1">
        <span className={fieldHint}>{filterLabels[key]}</span>
        {key === 'tags' || key === 'metadata' ? (
          <textarea
            className={cn(
              fieldClass,
              'block min-h-16 w-full rounded-md border px-3 py-2',
            )}
            placeholder={placeholder}
            value={filters[key]}
            onChange={(e) => change(e.target.value)}
          />
        ) : (
          <Input
            className={fieldClass}
            value={filters[key]}
            onChange={(e) => change(e.target.value)}
            placeholder={placeholder}
          />
        )}
      </label>
    )
  }

  function timing(
    value: string,
    set: (v: string) => void,
    seconds: number[],
    placeholder: string,
  ) {
    const options = Array.from(
      new Set([...seconds, ...(/^\d+$/.test(value) ? [Number(value)] : [])]),
    ).map((n) => ({ id: String(n), label: n ? durationLabel(n) : 'On demand' }))
    return (
      <Picker
        options={options}
        placeholder={placeholder}
        value={value}
        onChange={set}
      />
    )
  }
  const saveLabel = rule ? 'Save rule' : 'Create rule'
  return (
    <div
      className="@container flex h-full min-w-0 flex-col text-[13px] text-brand-main-100"
      {...replayMask}
    >
      <PageToolbar>
        <div className="min-w-0 flex-1 basis-0">
          <DetailHeading
            backTo="/evaluations/online-evals"
            backLabel="Live traffic"
            title={rule ? 'Edit rule' : 'New live rule'}
          />
        </div>
        <button
          type="button"
          className={QUIET_BUTTON}
          onClick={goBack}
          disabled={saving}
        >
          Cancel
        </button>
        <PrimaryAction
          label={saveLabel}
          icon={<CheckIcon />}
          disabled={!!invalid || saving}
          onClick={() => void save()}
          className="h-7"
        />
      </PageToolbar>
      <div className="min-h-0 flex-1 overflow-y-auto scrollbar-macos">
        <div className="max-w-4xl">
          <FormRow title="Live rule">
            <Input
              aria-label="Rule name"
              className={fieldClass}
              placeholder="Support response quality"
              value={name}
              maxLength={512}
              onChange={(e) => setName(e.target.value)}
            />
            <Input
              aria-label="Rule description"
              className={fieldClass}
              placeholder="What should this rule catch? (optional)"
              value={description}
              onChange={(e) => setDescription(e.target.value)}
            />
            <div className={fieldRow}>
              <span className={fieldHint}>Linked eval</span>
              <Picker
                placeholder="Linked evaluation"
                value={owner || 'standalone'}
                onChange={(v) => setOwner(v === 'standalone' ? '' : v)}
                options={[
                  { id: 'standalone', label: 'Standalone rule' },
                  ...list.map((e) => ({ id: e.id, label: e.name })),
                  ...(owner && !list.some((e) => e.id === owner)
                    ? [{ id: owner, label: from?.name || 'Current evaluation' }]
                    : []),
                ]}
              />
              {evaluations.hasNextPage && (
                <button
                  className={QUIET_BUTTON}
                  type="button"
                  disabled={evaluations.isFetchingNextPage}
                  onClick={() => void evaluations.fetchNextPage()}
                >
                  Load more evals
                </button>
              )}
              {evaluations.isError && (
                <button
                  className={QUIET_BUTTON}
                  type="button"
                  onClick={() => void evaluations.refetch()}
                >
                  Retry loading evals
                </button>
              )}
            </div>
            {owner && (
              <p className={fieldHint}>
                The rule appears on this evaluation. Its filters, schedule and
                scorers stay independent.
              </p>
            )}
          </FormRow>
          <FormRow title="Match traces">
            <p className={fieldHint}>
              Only responses that match every filter are eligible. Leave filters
              blank to include all traffic.
            </p>
            <div className="grid grid-cols-1 gap-2 @[650px]:grid-cols-3">
              {textFilter('model', 'Any model')}
              {textFilter('provider', 'Any provider')}
              {textFilter('environment', 'Any environment')}
            </div>
            <details
              open={
                !!(
                  filters.user_id ||
                  filters.session_id ||
                  filters.thread_id ||
                  filters.tags ||
                  filters.metadata
                )
              }
            >
              <summary className="w-fit cursor-pointer py-1 font-medium">
                Identity, tags and metadata
              </summary>
              <div className="grid grid-cols-1 gap-2 py-2 @[650px]:grid-cols-3">
                {textFilter('user_id', 'Any user')}
                {textFilter('session_id', 'Any session')}
                {textFilter('thread_id', 'Any thread')}
              </div>
              <div className="grid grid-cols-1 gap-2 @[650px]:grid-cols-2">
                {textFilter('tags', 'One tag per line')}
                {textFilter('metadata', 'region=west')}
              </div>
            </details>
            {extraKeys.length > 0 && (
              <Check checked={removeUnknown} onChange={setRemoveUnknown}>
                Remove unsupported filters ({extraKeys.join(', ')})
              </Check>
            )}
          </FormRow>
          <FormRow title="Scorers">
            <p className={fieldHint}>
              Live traffic has no reference answers. Only automated scorers that
              can grade a response on its own are available.
            </p>
            <div className={fieldRow}>
              <Picker
                placeholder="Add scorer"
                value=""
                disabled={!configs.some((c) => !ids.includes(c.id))}
                onChange={(id) => setIds((prev) => [...prev, id])}
                options={configs
                  .filter((c) => !ids.includes(c.id))
                  .map((c) => ({ id: c.id, label: c.name }))}
              />
              <Link
                to="/evaluations/score-configs/new"
                className={QUIET_BUTTON}
                target="_blank"
                rel="noopener noreferrer"
              >
                Create scorer
              </Link>
            </div>
            {ids.map((id, index) => (
              <div
                key={id}
                className="flex items-center gap-2 border-b border-[var(--es-edge)] py-1"
              >
                <span
                  className={cn(
                    'min-w-0 flex-1 truncate',
                    !selected[index] && 'text-danger',
                  )}
                >
                  {selected[index]?.name ?? 'Unavailable scorer'}
                </span>
                <button
                  type="button"
                  className={QUIET_BUTTON}
                  onClick={() => setIds((prev) => prev.filter((v) => v !== id))}
                >
                  <X />
                  Remove
                </button>
              </div>
            ))}
          </FormRow>
          <FormRow title="Sampling">
            <div className={fieldRow}>
              <span>Score</span>
              <Input
                className={cn(fieldClass, 'w-20 tabular-nums')}
                type="number"
                aria-label="Sample percentage"
                value={rate}
                min="0"
                max="100"
                step="any"
                onChange={(e) => setRate(e.target.value)}
              />
              <span>% of new matches from the last</span>
              {timing(
                lookback,
                setLookback,
                [300, 900, 3600, 21600, 86400, 604800],
                'Lookback',
              )}
            </div>
            <div className={fieldRow}>
              <span>{Number(interval) ? 'Check every' : 'Run'}</span>
              {timing(
                interval,
                setIntervalSeconds,
                [0, 60, 300, 900, 3600, 21600, 86400],
                'Run interval',
              )}
              <Check checked={enabled} onChange={setEnabled}>
                Enabled
              </Check>
            </div>
            {Number(interval) > Number(lookback) && (
              <p className="text-xs text-warning">
                The interval exceeds the lookback. Some traces will be skipped.
              </p>
            )}
            <p className={fieldHint}>
              Repeated runs skip previously checked traces. Model judges and
              code scorers can incur usage charges.
            </p>
          </FormRow>
        </div>
      </div>
      <div
        className={cn(
          'shrink-0 truncate border-t border-[var(--es-edge)] px-4 py-3',
          fieldHint,
          (create.error || update.error) && 'text-danger',
        )}
        role="status"
      >
        {update.error?.message ||
          create.error?.message ||
          invalid ||
          `${describeFilters(filter)} · ${rate}% · ${!enabled ? 'Paused' : Number(interval) ? 'Automatic' : 'Run manually'}`}
      </div>
    </div>
  )
}
