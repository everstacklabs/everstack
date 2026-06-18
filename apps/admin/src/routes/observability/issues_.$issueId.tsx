import { useMemo } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { z } from 'zod'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ui, recharts } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { ArrowLeft, Check, BellOff, RotateCcw, ChevronRight } from 'lucide-react'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { useIssue, useUpdateIssueStatus } from '@/hooks/observability/use-issues'
import { IssueStatusBadge, IssueCategoryBadge } from '@/components/observability/issue-status-badge'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'

dayjs.extend(relativeTime)

const { Button, Card, CardContent } = ui
const { Area, AreaChart, CartesianGrid, ResponsiveContainer, Tooltip: RechartsTooltip, XAxis, YAxis } = recharts

const detailSearchSchema = z.object({
  range: z
    .enum(Object.keys(TIME_RANGE_LABELS).filter((k) => k !== 'custom') as [string, ...string[]])
    .optional()
    .default('24h'),
})

export const Route = createFileRoute('/observability/issues_/$issueId')({
  component: IssueDetailPage,
  validateSearch: detailSearchSchema,
})

function tsToDate(ts?: { seconds: bigint; nanos: number }): Date | null {
  if (!ts) return null
  return new Date(Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1_000_000))
}

function IssueDetailPage() {
  const { issueId } = Route.useParams()
  const search = Route.useSearch()
  const navigate = useNavigate()
  const updateStatus = useUpdateIssueStatus()

  const { from, to } = useMemo(() => {
    const now = new Date()
    now.setSeconds(0, 0)
    const result = calculateTimeRange(search.range as TimeRangePreset, null)
    return { from: new Date(result.from), to: now }
  }, [search.range])

  const { data, isLoading } = useIssue(issueId, { from, to })
  const issue = data?.issue
  const occurrences = data?.occurrences ?? []

  const chartData = useMemo(
    () =>
      (data?.trend ?? []).map((p) => ({
        t: tsToDate(p.timestamp)?.getTime() ?? 0,
        count: Number(p.count),
      })),
    [data?.trend],
  )

  const setStatus = (status: IssueStatus) => {
    if (!issue) return
    updateStatus.mutate({
      fingerprint: issue.fingerprint,
      status,
      signature: issue.signature,
      title: issue.title,
    })
  }

  const openTrace = (traceId: string) =>
    (navigate as (opts: unknown) => void)({
      to: '/observability/traces',
      search: (prev: Record<string, unknown>) => ({ ...prev, live: 'false', range: search.range, trace: traceId }),
    })

  if (isLoading) {
    return (
      <div className="space-y-2 p-3">
        {[...Array(5)].map((_, i) => (
          <div key={i} className="h-16 animate-pulse rounded bg-brand-main-800/40" />
        ))}
      </div>
    )
  }

  if (!issue) {
    return (
      <div className="flex h-full flex-col items-center justify-center text-white/50">
        Issue not found in this window.
      </div>
    )
  }

  const firstSeen = tsToDate(issue.firstSeen)
  const lastSeen = tsToDate(issue.lastSeen)
  const isResolved = issue.status === IssueStatus.RESOLVED

  const stats = [
    { label: 'Events', value: issue.count.toString() },
    { label: 'First seen', value: firstSeen ? dayjs(firstSeen).fromNow() : '--' },
    { label: 'Last seen', value: lastSeen ? dayjs(lastSeen).fromNow() : '--' },
    { label: 'Provider', value: issue.provider || '--' },
    { label: 'Model', value: issue.model || '--' },
  ]

  return (
    <div className="h-full overflow-auto">
      <div className="flex items-center justify-between gap-3 border-b border-brand-main-700 px-3 py-2">
        <Button
          variant="ghost"
          size="sm"
          className="gap-1 text-white/70"
          onClick={() => navigate({ to: '/observability/issues', search: { range: search.range, status: 'all' } })}
        >
          <ArrowLeft className="h-4 w-4" />
          Issues
        </Button>
        <div className="flex items-center gap-2">
          {isResolved ? (
            <Button
              variant="outline"
              size="sm"
              className="gap-1"
              disabled={updateStatus.isPending}
              onClick={() => setStatus(IssueStatus.UNRESOLVED)}
            >
              <RotateCcw className="h-4 w-4" />
              Reopen
            </Button>
          ) : (
            <>
              <Button
                variant="outline"
                size="sm"
                className="gap-1"
                disabled={updateStatus.isPending}
                onClick={() => setStatus(IssueStatus.RESOLVED)}
              >
                <Check className="h-4 w-4" />
                Resolve
              </Button>
              <Button
                variant="ghost"
                size="sm"
                className="gap-1 text-white/70"
                disabled={updateStatus.isPending}
                onClick={() => setStatus(IssueStatus.IGNORED)}
              >
                <BellOff className="h-4 w-4" />
                Ignore
              </Button>
            </>
          )}
        </div>
      </div>

      <div className="space-y-3 p-3">
        <div className="flex flex-wrap items-center gap-2">
          <IssueStatusBadge status={issue.status} />
          <IssueCategoryBadge category={issue.category} />
          <h1 className="text-sm font-medium text-white" title={issue.title}>
            {issue.title || issue.signature || '(no message)'}
          </h1>
        </div>
        <div className="rounded border border-brand-main-700 bg-black/20 px-3 py-2 font-mono text-[11px] text-white/45 break-all">
          {issue.signature}
        </div>

        <div className="grid grid-cols-2 gap-2 md:grid-cols-5">
          {stats.map((s) => (
            <Card key={s.label} className="border-brand-main-600 bg-brand-main-900/50">
              <CardContent className="py-3">
                <div className="text-[11px] uppercase tracking-wide text-white/40">{s.label}</div>
                <div className="mt-1 truncate text-lg font-semibold text-white" title={s.value}>
                  {s.value}
                </div>
              </CardContent>
            </Card>
          ))}
        </div>

        <Card className="border-brand-main-600 bg-brand-main-900/50">
          <CardContent className="py-3">
            <div className="mb-2 text-xs font-medium text-white">Occurrences over time</div>
            {chartData.length > 0 ? (
              <ResponsiveContainer width="100%" height={160}>
                <AreaChart data={chartData} margin={{ top: 4, right: 8, left: -10, bottom: 0 }}>
                  <defs>
                    <linearGradient id="issue-trend" x1="0" y1="0" x2="0" y2="1">
                      <stop offset="5%" stopColor="#f87171" stopOpacity={0.3} />
                      <stop offset="95%" stopColor="#f87171" stopOpacity={0} />
                    </linearGradient>
                  </defs>
                  <CartesianGrid stroke="rgba(255,255,255,0.06)" strokeDasharray="3 3" />
                  <XAxis
                    dataKey="t"
                    stroke="rgba(255,255,255,0.3)"
                    fontSize={10}
                    tickLine={false}
                    axisLine={{ stroke: 'rgba(255,255,255,0.08)' }}
                    tickFormatter={(v: number) => dayjs(v).format('MMM D HH:mm')}
                  />
                  <YAxis stroke="rgba(255,255,255,0.3)" fontSize={10} tickLine={false} axisLine={false} width={32} allowDecimals={false} />
                  <RechartsTooltip
                    content={({ active, payload, label }) => {
                      if (!active || !payload?.length) return null
                      return (
                        <div className="rounded border border-brand-main-600 bg-brand-main-800/95 p-2 text-xs">
                          <div className="text-white/60">{dayjs(label as number).format('MMM D, HH:mm')}</div>
                          <div className="font-mono text-white">{payload[0]?.value} events</div>
                        </div>
                      )
                    }}
                  />
                  <Area type="monotone" dataKey="count" stroke="#f87171" fill="url(#issue-trend)" strokeWidth={1.5} />
                </AreaChart>
              </ResponsiveContainer>
            ) : (
              <div className="flex h-[160px] items-center justify-center text-xs text-white/40">No trend data</div>
            )}
          </CardContent>
        </Card>

        <Card className="border-brand-main-600 bg-brand-main-900/50">
          <CardContent className="py-3">
            <div className="mb-2 flex items-center gap-2 text-xs font-medium text-white">
              <Iconify.Icon icon="lucide:list" className="h-3.5 w-3.5 text-white/40" />
              Recent occurrences
            </div>
            <div className="divide-y divide-brand-main-800/60">
              {occurrences.map((o, i) => {
                const d = tsToDate(o.timestamp)
                return (
                  <button
                    key={`${o.traceId}-${i}`}
                    type="button"
                    onClick={() => openTrace(o.traceId)}
                    className="flex w-full items-center gap-3 px-1 py-2 text-left hover:bg-brand-secondary-500/10"
                  >
                    <span className="font-mono text-[11px] text-brand-secondary-300">{o.traceId.slice(0, 8)}</span>
                    <span className="truncate text-xs text-white/70">{o.spanName || o.message}</span>
                    <span className="ml-auto shrink-0 text-[11px] text-white/35">
                      {d ? dayjs(d).fromNow() : ''}
                    </span>
                    <ChevronRight className="h-3.5 w-3.5 shrink-0 text-white/30" />
                  </button>
                )
              })}
              {occurrences.length === 0 && (
                <div className="py-3 text-xs text-white/40">No occurrences in this window.</div>
              )}
            </div>
          </CardContent>
        </Card>
      </div>
    </div>
  )
}
