import {
  useInfiniteQuery,
  useQuery,
  useMutation,
  useQueryClient,
  type UseQueryResult,
  type UseMutationResult,
} from '@tanstack/react-query'
import {
  listEvaluations,
  getPlaygroundPage,
  type PlaygroundFilter,
  getDatasetQuality,
  getTrafficQuality,
  getReviewQuality,
  type QualityQuery,
  type ReviewQuery,
  getEvaluation,
  saveEvaluation,
  deleteEvaluation,
  launchEvaluation,
  listEvalRuns,
  getEvalRun,
  createEvalRun,
  cancelEvalRun,
  deleteEvalRun,
  retryEvalRun,
  getEvalRunItems,
  getEvalRunSummary,
  compareEvalRuns,
  listComparisonRows,
  type ListComparisonRowsParams,
  setBaseline,
  listEvalSchedules,
  createEvalSchedule,
  updateEvalSchedule,
  deleteEvalSchedule,
  listScoreEvidence,
  type ScoreFilter,
  listSamplingEvalRules,
  createSamplingEvalRule,
  updateSamplingEvalRule,
  deleteSamplingEvalRule,
  runSamplingEvalRuleNow,
  type CreateEvalRunParams,
  type CreateEvalScheduleParams,
  type UpdateEvalScheduleParams,
  type CreateSamplingEvalRuleParams,
  type UpdateSamplingEvalRuleParams,
  type EvalRun,
  type GetEvalRunItemsParams,
  type EvalSchedule,
  type SamplingEvalRule,
} from '@/server/evals'
import type {
  GetEvalRunSummaryResponse,
  CompareEvalRunsResponse,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import { Code, ConnectError } from '@everstack/client'
import { useOrganizationId } from './use-evaluation-org'

const EVALUATIONS_KEY = ['evaluations']
const EVAL_RUNS_KEY = ['eval-runs']
const EVAL_RUN_ITEMS_KEY = ['eval-run-items']
const EVAL_RUN_SUMMARY_KEY = ['eval-run-summary']
const COMPARISON_ROWS_KEY = ['comparison-rows']
const EVAL_SCHEDULES_KEY = ['eval-schedules']
const SAMPLING_RULES_KEY = ['sampling-eval-rules']

const inProgress = (run?: EvalRun) =>
  run?.status === 'pending' || run?.status === 'running'

export function useEvaluations(datasetId?: string, promptId?: string) {
  const orgId = useOrganizationId()
  return useInfiniteQuery({
    queryKey: [...EVALUATIONS_KEY, orgId, 'list', datasetId, promptId],
    queryFn: ({ pageParam }) => listEvaluations(pageParam, datasetId, promptId),
    initialPageParam: 0,
    getNextPageParam: (page, _, offset) => {
      const next = offset + page.evaluations.length
      return next > offset && next < page.total ? next : undefined
    },
    enabled: !!orgId,
    refetchInterval: (q) =>
      q.state.data?.pages.some((page) =>
        page.evaluations.some((e) => inProgress(e.latestRun)),
      )
        ? 3000
        : 30_000,
  })
}

export function useEvaluation(id: string) {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVALUATIONS_KEY, orgId, 'detail', id],
    queryFn: () => getEvaluation(id),
    enabled: !!orgId && !!id,
    refetchInterval: (q) =>
      inProgress(q.state.data?.latestRun) ? 3000 : 30_000,
  })
}

export function useEvaluationHistory(evaluationId: string, offset = 0) {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_RUNS_KEY, orgId, 'history', evaluationId, offset],
    queryFn: () => listEvalRuns({ evaluationId, offset, limit: 25 }),
    enabled: !!orgId && !!evaluationId,
    refetchInterval: (q) =>
      q.state.data?.evalRuns.some(inProgress) ? 3000 : 30_000,
  })
}

export function useSaveEvaluation() {
  const client = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: saveEvaluation,
    onSuccess: (saved) => {
      client.setQueryData(
        [...EVALUATIONS_KEY, orgId, 'detail', saved.id],
        saved,
      )
      void client.invalidateQueries({ queryKey: ['score-configs'] })
      client.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      void client.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
    },
  })
}

export function useDeleteEvaluation() {
  const client = useQueryClient()
  return useMutation({
    mutationFn: deleteEvaluation,
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['score-configs'] })
      client.invalidateQueries({
        queryKey: EVALUATIONS_KEY,
        refetchType: 'none',
      })
      void client.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
    },
  })
}

export function useLaunchEvaluation() {
  const client = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: launchEvaluation,
    onSuccess: (run) => {
      client.setQueryData([...EVAL_RUNS_KEY, 'detail', orgId, run.id], run)
      void client.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      void client.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
    },
  })
}

export function useWorkbenchHistory(view: 'drafts' | 'completed') {
  const orgId = useOrganizationId()
  return useInfiniteQuery({
    queryKey: [...EVAL_RUNS_KEY, orgId, 'playground', view],
    initialPageParam: 0,
    enabled: !!orgId,
    queryFn: ({ pageParam }) =>
      listEvalRuns({
        offset: pageParam,
        limit: 12,
        tenantId: orgId,
        ...(view === 'drafts'
          ? { runTrigger: 'playground' }
          : { status: 'completed' }),
      }),
    getNextPageParam: (page, _, offset) => {
      const next = offset + page.evalRuns.length
      return next > offset && next < page.total ? next : undefined
    },
    refetchInterval: (q) =>
      q.state.data?.pages.some((p) => p.evalRuns.some(inProgress))
        ? 3000
        : false,
  })
}

export function useEvalRuns(
  datasetId?: string,
): UseQueryResult<EvalRun[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_RUNS_KEY, orgId, datasetId],
    queryFn: async () => {
      const response = await listEvalRuns({ tenantId: orgId, datasetId })
      return response.evalRuns ?? []
    },
    enabled: !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 15_000,
    refetchInterval: (q) => (q.state.data?.some(inProgress) ? 3000 : 30_000),
  })
}

export function useEvalRun(
  runId: string,
): UseQueryResult<EvalRun | undefined, Error> {
  const orgId = useOrganizationId()
  const query = useQuery({
    queryKey: [...EVAL_RUNS_KEY, 'detail', orgId, runId],
    queryFn: async () => {
      const response = await getEvalRun(runId, orgId)
      return response.evalRun
    },
    enabled: !!runId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 2_000,
    refetchInterval: (query) => {
      const status = query.state.data?.status.toLowerCase()
      if (status === 'pending' || status === 'running') return 3_000
      return false
    },
  })
  return query
}

export function useEvalRunItems(
  params: GetEvalRunItemsParams,
  active = false,
  enabled = true,
) {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_RUN_ITEMS_KEY, orgId, params],
    queryFn: () => getEvalRunItems({ ...params, tenantId: orgId }),
    enabled: enabled && !!params.runId && !!orgId,
    refetchInterval: active ? 3000 : false,
    staleTime: active ? 0 : 2000,
  })
}

export function useEvalRunSummary(
  runId: string,
  isActive = false,
): UseQueryResult<GetEvalRunSummaryResponse | undefined, Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_RUN_SUMMARY_KEY, orgId, runId],
    queryFn: async () => {
      return await getEvalRunSummary(runId, orgId)
    },
    enabled: !!runId && !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 2_000,
    refetchInterval: isActive ? 5_000 : false,
  })
}

export function useCreateEvalRun() {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Omit<CreateEvalRunParams, 'tenantId'>) =>
      createEvalRun({ ...params, tenantId: orgId }),
    onSuccess: ({ evalRun }) => {
      if (evalRun)
        queryClient.setQueryData(
          [...EVAL_RUNS_KEY, 'detail', orgId, evalRun.id],
          evalRun,
        )
      void queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
    },
  })
}

export function useCancelEvalRun(): UseMutationResult<unknown, Error, string> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => cancelEvalRun(id, orgId),
    onSuccess: async () => {
      void queryClient.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
    },
  })
}

export function useDeleteEvalRun(): UseMutationResult<unknown, Error, string> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteEvalRun(id, orgId),
    onSuccess: async () => {
      void queryClient.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
    },
  })
}

export function useRetryEvalRun(): UseMutationResult<
  unknown,
  Error,
  { id: string; retryAll: boolean }
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: ({ id, retryAll }) => retryEvalRun(id, orgId, retryAll),
    onSuccess: async () => {
      void queryClient.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUN_ITEMS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUN_SUMMARY_KEY })
    },
  })
}

export function useCompareEvalRuns(
  runIds: string[],
  opts?: { persist?: boolean },
): UseQueryResult<CompareEvalRunsResponse, Error> {
  const orgId = useOrganizationId()
  const persist = opts?.persist ?? false
  // The first run is the baseline. Swapping sides reverses every delta.
  const key = runIds
  return useQuery({
    queryKey: [...EVAL_RUNS_KEY, 'compare', orgId, key, persist],
    queryFn: async () => {
      if (!persist) return compareEvalRuns({ tenantId: orgId, runIds })
      try {
        return await compareEvalRuns({ tenantId: orgId, runIds, persist: true })
      } catch (err) {
        // Materialization requires both runs terminal. While one is
        // still in flight, fall back to a verdict-only preview (no
        // comparisonId, so no per-row grid) instead of erroring.
        if (
          err instanceof ConnectError &&
          err.code === Code.FailedPrecondition
        ) {
          return compareEvalRuns({ tenantId: orgId, runIds, persist: false })
        }
        throw err
      }
    },
    enabled: !!orgId && runIds.length >= 2,
    refetchInterval: (q) =>
      q.state.data?.evalRuns.some(inProgress) ? 3000 : false,
    refetchOnWindowFocus: false,
    staleTime: 5_000,
  })
}

export function useComparisonPages(
  comparisonId: string,
  filters: Omit<
    ListComparisonRowsParams,
    'tenantId' | 'comparisonId' | 'offset'
  >,
) {
  const tenantId = useOrganizationId()
  return useInfiniteQuery({
    queryKey: [...COMPARISON_ROWS_KEY, tenantId, comparisonId, filters],
    queryFn: ({ pageParam, signal }) =>
      listComparisonRows(
        { tenantId, comparisonId, ...filters, offset: pageParam },
        signal,
      ),
    initialPageParam: 0,
    getNextPageParam: (last, _, offset) => {
      const next = offset + last.rows.length
      return next > offset && next < last.total ? next : undefined
    },
    enabled: !!tenantId && !!comparisonId,
    staleTime: 30_000,
    refetchOnWindowFocus: false,
  })
}

// ─── Baseline ────────────────────────────────────────────────────────

export function useSetBaseline(): UseMutationResult<unknown, Error, string> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (runId: string) => setBaseline(runId, orgId),
    onSuccess: async () => {
      void queryClient.invalidateQueries({ queryKey: EVALUATIONS_KEY })
      await queryClient.invalidateQueries({ queryKey: EVAL_RUNS_KEY })
    },
  })
}

// ─── Eval Schedules ──────────────────────────────────────────────────

export function useEvalSchedules(
  datasetId?: string,
): UseQueryResult<EvalSchedule[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_SCHEDULES_KEY, orgId, datasetId],
    queryFn: async () => {
      const response = await listEvalSchedules({ tenantId: orgId, datasetId })
      return response.schedules ?? []
    },
    enabled: !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 15_000,
    refetchInterval: 60_000,
  })
}

export function useCreateEvalSchedule(): UseMutationResult<
  unknown,
  Error,
  Omit<CreateEvalScheduleParams, 'tenantId'>
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => createEvalSchedule({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
    },
  })
}

export function useUpdateEvalSchedule(): UseMutationResult<
  unknown,
  Error,
  Omit<UpdateEvalScheduleParams, 'tenantId'>
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params) => updateEvalSchedule({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
    },
  })
}

export function useDeleteEvalSchedule(): UseMutationResult<
  unknown,
  Error,
  string
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteEvalSchedule(id, orgId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: EVAL_SCHEDULES_KEY })
    },
  })
}

// ─── Sampling / Online Eval Rules ────────────────────────────────────

export function useSamplingEvalRules(
  enabledOnly = false,
  evaluationId?: string,
): UseQueryResult<SamplingEvalRule[], Error> {
  const orgId = useOrganizationId()
  return useQuery({
    queryKey: [...SAMPLING_RULES_KEY, orgId, enabledOnly, evaluationId],
    queryFn: async () => {
      const rules: SamplingEvalRule[] = []
      for (;;) {
        const page = await listSamplingEvalRules({
          tenantId: orgId,
          enabledOnly,
          evaluationId,
          offset: rules.length,
          limit: 200,
        })
        rules.push(...page.rules)
        if (!page.rules.length || rules.length >= page.total) return rules
      }
    },
    enabled: !!orgId,
    refetchOnWindowFocus: false,
    staleTime: 15_000,
    refetchInterval: (q) =>
      q.state.data?.some((r) => r.running) ? 3000 : 30_000,
  })
}

export function useCreateSamplingEvalRule() {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Omit<CreateSamplingEvalRuleParams, 'tenantId'>) =>
      createSamplingEvalRule({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['score-configs'] })
      queryClient.invalidateQueries({ queryKey: SAMPLING_RULES_KEY })
    },
  })
}

export function useUpdateSamplingEvalRule() {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (params: Omit<UpdateSamplingEvalRuleParams, 'tenantId'>) =>
      updateSamplingEvalRule({ ...params, tenantId: orgId }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['score-configs'] })
      queryClient.invalidateQueries({ queryKey: SAMPLING_RULES_KEY })
    },
  })
}

export function useDeleteSamplingEvalRule(): UseMutationResult<
  unknown,
  Error,
  string
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: (id: string) => deleteSamplingEvalRule(id, orgId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['score-configs'] })
      queryClient.invalidateQueries({ queryKey: SAMPLING_RULES_KEY })
    },
  })
}

export function useRunSamplingEvalRuleNow(): UseMutationResult<
  {
    tracesMatched: number
    tracesSampled: number
    scoresRecorded: number
    error: string
  },
  Error,
  string
> {
  const queryClient = useQueryClient()
  const orgId = useOrganizationId()
  return useMutation({
    mutationFn: async (id: string) => {
      const res = await runSamplingEvalRuleNow(id, orgId)
      return {
        tracesMatched: Number(res.tracesMatched ?? 0),
        tracesSampled: Number(res.tracesSampled ?? 0),
        scoresRecorded: Number(res.scoresRecorded ?? 0),
        error: res.error ?? '',
      }
    },
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: SAMPLING_RULES_KEY }),
        queryClient.invalidateQueries({
          queryKey: ['score-evidence', orgId, 'traffic'],
        }),
      ])
    },
  })
}

export function useScoreEvidence(filter: ScoreFilter) {
  const orgId = useOrganizationId()
  return useInfiniteQuery({
    queryKey: [
      'score-evidence',
      orgId,
      filter.source,
      filter.scorerId,
      filter.ruleId,
    ],
    enabled: !!orgId && !!(filter.scorerId || filter.ruleId),
    queryFn: ({ pageParam }) => listScoreEvidence(filter, pageParam),
    initialPageParam: 0,
    getNextPageParam: (page, _, offset) =>
      page.hasMore && page.scores.length
        ? offset + page.scores.length
        : undefined,
    retry: false,
    refetchInterval: filter.source === 'traffic' ? 30000 : false,
  })
}

export function useDatasetQuality(evaluationId?: string) {
  const tenant = useOrganizationId()
  return useQuery({
    queryKey: [...EVAL_RUNS_KEY, 'quality', tenant, evaluationId],
    enabled: !!tenant,
    queryFn: ({ signal }) => getDatasetQuality(evaluationId, signal),
    refetchInterval: (q) =>
      q.state.data?.measures.some(
        (m) => m.status === 'running' || m.status === 'pending',
      )
        ? 3000
        : 30_000,
    retry: false,
  })
}

export function useTrafficQuality(query: QualityQuery) {
  const tenant = useOrganizationId()
  return useQuery({
    queryKey: [...SAMPLING_RULES_KEY, 'quality', tenant, query],
    enabled: !!tenant,
    queryFn: ({ signal }) => getTrafficQuality(query, signal),
    refetchInterval: 30_000,
    retry: false,
  })
}

export function useReviewQuality(query: ReviewQuery, enabled = true) {
  const tenant = useOrganizationId()
  return useQuery({
    queryKey: ['quality-reviews', tenant, query],
    enabled: !!tenant && enabled,
    queryFn: ({ signal }) => getReviewQuality(query, signal),
    refetchInterval: 30_000,
    retry: false,
    staleTime: 5000,
  })
}

export function usePlaygroundPage(filter: PlaygroundFilter, status?: string) {
  const tenant = useOrganizationId()
  const active = status === 'running' || status === 'pending'
  return useQuery({
    queryKey: [...EVAL_RUN_ITEMS_KEY, 'playground', tenant, filter, status],
    queryFn: ({ signal }) => getPlaygroundPage(filter, signal),
    enabled: !!tenant && !!(filter.draftRunId || filter.selection?.runId),
    refetchInterval: active ? 1500 : false,
    staleTime: active ? 0 : 3000,
    retry: false,
  })
}
