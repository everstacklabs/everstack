import { useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { Iconify } from '@everstack/ui/icons'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { TIME_RANGE_LABELS, calculateTimeRange } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'
import { useIssues } from '@/hooks/observability/use-issues'
import { IssueStatusBadge, IssueCategoryBadge } from '@/components/observability/issue-status-badge'
import { IssueStatus } from '@everstack/proto/everstack/issues/v1/issues_pb'
import type { Issue } from '@everstack/proto/everstack/issues/v1/issues_pb'

dayjs.extend(relativeTime)

const issuesSearchSchema = z.object({
  range: z
    .enum(Object.keys(TIME_RANGE_LABELS).filter((k) => k !== 'custom') as [string, ...string[]])
    .optional()
    .default('24h'),
  status: z.enum(['all', 'unresolved', 'regressed', 'resolved', 'ignored']).optional().default('all'),
  q: z.string().optional(),
})

export const Route = createFileRoute('/observability/issues')({
  component: IssuesPage,
  validateSearch: issuesSearchSchema,
})

const STATUS_TO_ENUM: Record<string, IssueStatus | undefined> = {
  all: undefined,
  unresolved: IssueStatus.UNRESOLVED,
  regressed: IssueStatus.REGRESSED,
  resolved: IssueStatus.RESOLVED,
  ignored: IssueStatus.IGNORED,
}

function tsToDate(ts?: { seconds: bigint; nanos: number }): Date | null {
  if (!ts) return null
  return new Date(Number(ts.seconds) * 1000 + Math.floor(ts.nanos / 1_000_000))
}

function IssuesPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()

  const { from, to } = useMemo(() => {
    const now = new Date()
    now.setSeconds(0, 0)
    const result = calculateTimeRange(search.range as TimeRangePreset, null)
    return { from: new Date(result.from), to: now }
  }, [search.range])

  const { data, isLoading } = useIssues({
    from,
    to,
    statusFilter: STATUS_TO_ENUM[search.status],
    query: search.q,
    limit: 200,
  })

  const issues = data?.issues ?? EMPTY_ISSUES

  const columns: ColumnConfig<Issue>[] = useMemo(
    () => [
      {
        id: 'count',
        header: 'Events',
        width: 90,
        render: (row) => (
          <span className="rounded border border-red-500/25 bg-red-500/15 px-1.5 py-0.5 font-mono text-xs text-red-300">
            {row.count.toString()}
          </span>
        ),
      },
      {
        id: 'title',
        header: 'Issue',
        width: 460,
        render: (row) => (
          <div className="min-w-0">
            <div className="flex items-center gap-2">
              <IssueCategoryBadge category={row.category} />
              <span className="truncate text-sm text-white" title={row.title}>
                {row.title || row.signature || '(no message)'}
              </span>
            </div>
            {(row.provider || row.model) && (
              <div className="mt-0.5 truncate text-[11px] text-white/40">
                {[row.provider, row.model].filter(Boolean).join(' · ')}
              </div>
            )}
          </div>
        ),
      },
      {
        id: 'status',
        header: 'Status',
        width: 130,
        render: (row) => <IssueStatusBadge status={row.status} />,
      },
      {
        id: 'first',
        header: 'First seen',
        width: 120,
        render: (row) => {
          const d = tsToDate(row.firstSeen)
          return <span className="text-xs text-white/50">{d ? dayjs(d).fromNow() : '--'}</span>
        },
      },
      {
        id: 'last',
        header: 'Last seen',
        width: 120,
        render: (row) => {
          const d = tsToDate(row.lastSeen)
          return <span className="text-xs text-white/50">{d ? dayjs(d).fromNow() : '--'}</span>
        },
      },
    ],
    [],
  )

  if (!isLoading && issues.length === 0) {
    return (
      <div className="flex h-full flex-col items-center justify-center">
        <div className="relative mb-6">
          <div className="absolute inset-0 rounded-full bg-brand-secondary-500/20 blur-xl" />
          <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
            <Iconify.Icon icon="lucide:shield-check" className="size-8 text-brand-secondary-400" />
          </div>
        </div>
        <h3 className="mb-2 text-base font-medium text-white">No issues in this window</h3>
        <p className="max-w-sm text-center text-sm leading-relaxed text-white/50">
          Recurring failures are grouped into issues here. Nothing matched the selected status and
          time range.
        </p>
      </div>
    )
  }

  return (
    <div className="h-full overflow-auto p-3">
      <ResponsiveTable
        columns={columns}
        data={issues}
        isLoading={isLoading}
        enableResizing
        minTableWidth="100%"
        emptyMessage="No issues found."
        rowKey={(row: Issue) => row.fingerprint}
        onRowClick={(row: Issue) =>
          navigate({
            to: '/observability/issues/$issueId',
            params: { issueId: row.fingerprint },
            search: { range: search.range },
          })
        }
      />
    </div>
  )
}

const EMPTY_ISSUES: Issue[] = []
