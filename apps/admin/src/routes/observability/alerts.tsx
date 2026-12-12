import { RelativeTime } from '@everstack/admin-core'
import { replayMask } from '@/lib/replay-privacy'
import { destinationFor, targetTypeLabel } from '@/components/observability/alerts/destinations'
import { clearRefusedTargetKind, noteRefusedTargetKind, showAlertPlanError } from '@/lib/alert-plan-error'
import { summarizeAddresses } from '@/lib/alert-email-addresses'
import { Fragment, useRef, useState, useMemo, type ReactNode } from 'react'
import { createFileRoute, Link } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { FeatureGatedError } from '@/components/ee/feature-gated-error'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { Button, toast } from '@everstack/ui/components'
import { Zap } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { z } from 'zod'
import {
    useAlertRules,
    useAlertEvents,
    useNotificationTargets,
    useAlertsSummary,
    useUpdateAlertRule,
    useDeleteAlertRule,
    useUpdateNotificationTarget,
    useDeleteNotificationTarget,
    useTestNotificationTarget,
    useAcknowledgeAlert,
    useResolveAlert,
    useOrganizationId,
} from '@/hooks/observability/use-alerts'
import {
    AlertCategory,
    AlertSeverity,
    NotificationTargetType,
    ComparisonOperator,
} from '@/server/alerts'
import type { AlertRule, AlertEvent, NotificationTarget } from '@/server/alerts'
import { NotificationTargetSheet } from '@/components/observability/alerts/destination-sheet'
import { AlertRuleSheet } from '@/components/observability/alerts/alert-rule-sheet'
import { useChannels } from '@/hooks/deployments/use-channels'
import { IssueTargetsDialog, SpikeThresholdPopover } from '@/components/observability/issues/issue-rule-dialog'
import { BuiltinRulesDialog } from '@/components/observability/alerts/builtin-rules-dialog'
import { describeMetric } from '@/components/observability/alerts/alert-metrics'
import {
    isIssueRule,
    issueEventCount,
    issueEventHeadline,
    issuePath,
    issueRuleSummary,
    sortIssueRules,
    DEFAULT_SPIKE_THRESHOLD,
    DEFAULT_SPIKE_WINDOW,
} from '@/components/observability/issues/issue-alerts'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { PageViews } from '@/components/layout/shell/page-views'
import { FilterMenu, OverflowMenu, PrimaryAction, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import {
    InfoTip,
    MUTED_TEXT_CLASS,
    ROW_DIVIDER,
    RuleIcon,
    Sentence,
    SkelLine,
    SkelRows,
    type Seg,
} from '@everstack/ui/rows'

const PLATFORM_ICONS: Record<number, { icon: string; label: string }> = {
    1: { icon: 'simple-icons:discord', label: 'Discord' },
    2: { icon: 'simple-icons:slack', label: 'Slack' },
    3: { icon: 'simple-icons:telegram', label: 'Telegram' },
}

const {
    Dialog,
    DialogContent,
    DialogTitle,
    DialogDescription,
    DropdownMenuItem,
    Switch,
} = ui

const EVENT_STATUSES = ['firing', 'acknowledged', 'resolved'] as const
type EventStatus = (typeof EVENT_STATUSES)[number]

const alertsSearchSchema = z.object({
    tab: z.enum(['rules', 'history', 'targets', 'destinations']).optional().default('rules').catch('rules'),
    /** Rules: a category label (performance, cost, provider, custom). */
    category: z.string().optional(),
    /** History: an event status. */
    status: z.enum(EVENT_STATUSES).optional().catch(undefined),
})
type AlertsTab = z.infer<typeof alertsSearchSchema>['tab']

/** What the page remembers between visits: its view and filters. */
const MEMORY_KEYS = ['tab', 'category', 'status'] as const

export const Route = createFileRoute('/observability/alerts')({
    component: AlertsPage,
    validateSearch: alertsSearchSchema,
    beforeLoad: restorePageMemory('alerts', MEMORY_KEYS, (s) => alertsSearchSchema.safeParse(s).success),
})

function capitalize(s: string): string {
    return s.charAt(0).toUpperCase() + s.slice(1)
}

// ─── Helpers ─────────────────────────────────────────────────────────

function categoryLabel(c: number): string {
    switch (c) {
        case AlertCategory.PERFORMANCE: return 'performance'
        case AlertCategory.COST: return 'cost'
        case AlertCategory.PROVIDER: return 'provider'
        case AlertCategory.CUSTOM: return 'custom'
        case AlertCategory.ISSUES: return 'issues'
        default: return 'unknown'
    }
}

/** A rule's category: the built-in issue rules are always "issues". */
function ruleCategory(rule: AlertRule): string {
    return isIssueRule(rule) ? 'issues' : categoryLabel(rule.category)
}

function severityLabel(s: number): string {
    switch (s) {
        case AlertSeverity.CRITICAL: return 'critical'
        case AlertSeverity.WARNING: return 'warning'
        case AlertSeverity.INFO: return 'info'
        default: return 'unknown'
    }
}

function statusStr(s: number): string {
    switch (s) {
        case 1: return 'firing'
        case 2: return 'acknowledged'
        case 3: return 'resolved'
        default: return 'unknown'
    }
}

// ─── Main Page ───────────────────────────────────────────────────────

function AlertsPage() {
    const gate = useFeatureGate(FeatureKey.ALERTS)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Alerts"
                description="Alert evaluation and routing for production monitoring."
                requiredTier="Build"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <AlertsPageContent />
}

function AlertsPageContent() {
    const search = Route.useSearch()
    const tab = search.tab === 'targets' ? 'destinations' : search.tab
    const navigate = Route.useNavigate()
    const { data: summary } = useAlertsSummary()
    const { data: rules } = useAlertRules()
    const { data: events } = useAlertEvents()
    const { data: targets } = useNotificationTargets()
    const [addingBuiltins, setAddingBuiltins] = useState(false)
    // The row's one primary action follows the open view, as it did in the
    // topbar: a destination on Destinations, a rule everywhere else. The page
    // only renders past the Alerts feature gate (AlertsPage), which is the
    // gate the topbar action checked.
    const [creatingRule, setCreatingRule] = useState(false)
    const [creatingDestination, setCreatingDestination] = useState(false)
    useRememberPage('alerts', search, MEMORY_KEYS)

    const update = (patch: Partial<z.infer<typeof alertsSearchSchema>>) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    // Filters list the values the data has, with how many rows have each.
    const categoryOptions = useMemo(() => {
        const counts = new Map<string, number>()
        for (const r of rules ?? []) counts.set(ruleCategory(r), (counts.get(ruleCategory(r)) ?? 0) + 1)
        if (search.category && !counts.has(search.category)) counts.set(search.category, 0)
        return [...counts].sort(([a], [b]) => a.localeCompare(b)).map(([value, count]) => ({ value, label: capitalize(value), count }))
    }, [rules, search.category])
    const statusOptions = useMemo(
        () =>
            EVENT_STATUSES.map(st => ({
                value: st,
                label: capitalize(st),
                count: events?.filter(e => statusStr(e.status) === st).length ?? 0,
            })),
        [events],
    )

    const filters: FilterDimension[] =
        tab === 'rules' && (rules?.length ?? 0) > 0
            ? [{ key: 'category', label: 'Category', value: search.category, options: categoryOptions, onChange: (category) => update({ category }) }]
            : tab === 'history' && (events?.length ?? 0) > 0
              ? [{
                    key: 'status',
                    label: 'Status',
                    value: search.status,
                    options: statusOptions,
                    onChange: (status) => update({ status: status as EventStatus | undefined }),
                }]
              : []

    return (
        <div className="flex flex-col h-full w-full">
            <PageToolbar>
                <PageViews<AlertsTab>
                    label="Alerts views"
                    value={tab}
                    onChange={(value) => update({ tab: value })}
                    tabs={[
                        { key: 'rules', label: 'Rules', count: summary?.totalRules ?? rules?.length },
                        {
                            key: 'history',
                            label: 'History',
                            // Only firing alerts are worth a number here.
                            count: summary && summary.firingCount > 0 ? summary.firingCount : undefined,
                            countTone: 'alert',
                        },
                        { key: 'destinations', label: 'Destinations', count: targets?.length },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    <FilterMenu compact dimensions={filters} />
                    {tab === 'rules' && (
                        <OverflowMenu
                            actions={[
                                {
                                    key: 'seed',
                                    label: 'Add built-in rules',
                                    icon: <Zap />,
                                    onSelect: () => setAddingBuiltins(true),
                                },
                            ]}
                        />
                    )}
                    {tab === 'destinations' ? (
                        <PrimaryAction compact
                            label="New destination"
                            className="h-7"
                            onClick={() => setCreatingDestination(true)}
                        />
                    ) : (
                        <PrimaryAction compact label="Create alert rule" className="h-7" onClick={() => setCreatingRule(true)} />
                    )}
                </div>
            </PageTabsTrailing>

            <div className="flex-1 overflow-hidden flex flex-col">
                {tab === 'rules' && (
                    <RulesTab
                        category={search.category}
                        onClearCategory={() => update({ category: undefined })}
                        onAddBuiltins={() => setAddingBuiltins(true)}
                        onCreateRule={() => setCreatingRule(true)}
                    />
                )}
                {tab === 'history' && <HistoryTab status={search.status} onClearStatus={() => update({ status: undefined })} />}
                {tab === 'destinations' && <TargetsTab />}
            </div>
            <BuiltinRulesDialog open={addingBuiltins} onOpenChange={setAddingBuiltins} />
            <AlertRuleSheet mode="create" open={creatingRule} onOpenChange={setCreatingRule} />
            <NotificationTargetSheet mode="create" open={creatingDestination} onOpenChange={setCreatingDestination} />
        </div>
    )
}

// ─── Rows ────────────────────────────────────────────────────────────

const plain = (text: string): Seg => ({ text })
const strong = (text: string): Seg => ({ text, strong: true })

/** The leading mark for a rule, by its category. */
const CATEGORY_ICON: Record<string, string> = {
    issues: 'lucide:bug',
    cost: 'lucide:coins',
    performance: 'lucide:gauge',
    provider: 'lucide:server',
    custom: 'lucide:sliders-horizontal',
}

const SEVERITY_TONE: Record<string, string> = {
    critical: 'text-danger',
    warning: 'text-warning',
    info: 'text-info',
}

const OPERATOR_WORDS: Record<number, string> = {
    [ComparisonOperator.GT]: 'is above',
    [ComparisonOperator.LT]: 'is below',
    [ComparisonOperator.GTE]: 'is at or above',
    [ComparisonOperator.LTE]: 'is at or below',
}

/** "5 min", "1 hour", "2 days"; whole units only, as rule windows are. */
function durationWords(seconds: number): string {
    const unit = (n: number, word: string) => `${n} ${word}${n === 1 ? '' : 's'}`
    if (seconds % 86400 === 0) return unit(seconds / 86400, 'day')
    if (seconds % 3600 === 0) return unit(seconds / 3600, 'hour')
    if (seconds % 60 === 0) return `${seconds / 60} min`
    return `${seconds} s`
}

/** A rule written out: what it watches and when it fires. */
function ruleSentence(rule: AlertRule): Seg[] {
    switch (rule.metric) {
        case 'issue.new':
            return [plain('Alert when a '), strong('new issue'), plain(' appears')]
        case 'issue.regressed':
            return [plain('Alert when a '), strong('resolved issue'), plain(' comes back')]
        case 'issue.spike': {
            const seconds = rule.durationSeconds || DEFAULT_SPIKE_WINDOW
            const window = durationWords(seconds)
            return [
                plain('Alert when an issue reaches '),
                strong(`${rule.threshold || DEFAULT_SPIKE_THRESHOLD} events in ${window}`),
                plain(`, 3× the ${seconds === 3600 ? 'hour' : window} before`),
            ]
        }
    }
    const segs = [
        plain('Alert when '),
        strong(describeMetric(rule.metric).label),
        plain(` ${OPERATOR_WORDS[rule.operator] ?? 'is above'} `),
        strong(String(rule.threshold)),
    ]
    if (rule.durationSeconds > 0) segs.push(plain(' over '), strong(durationWords(rule.durationSeconds)))
    return segs
}

/** Meta parts joined with a quiet dot. */
function Meta({ parts, className }: { parts: ReactNode[]; className?: string }) {
    const shown = parts.filter(p => p !== null && p !== undefined && p !== false && p !== '')
    return (
        <p className={cn('text-xs text-brand-main-400', className)}>
            {shown.map((p, i) => (
                <Fragment key={i}>
                    {i > 0 && <span aria-hidden> · </span>}
                    {p}
                </Fragment>
            ))}
        </p>
    )
}

/**
 * Admin lists run the full width of the frame, flush, with their rows in
 * line with the toolbar above; no card around them.
 */
const LIST_CLASS = cn(ROW_DIVIDER, 'border-y border-brand-main-600/60')

/** A group's title band: the title, its count and an info tip. */
function GroupHead({ title, count, info }: { title: string; count: number; info?: string }) {
    return (
        <div className="flex items-center gap-1.5 px-4 pt-5 pb-2">
            <h2 className="text-[13px] font-medium text-brand-main-50">{title}</h2>
            {info && <InfoTip label={`About ${title.toLowerCase()}`}>{info}</InfoTip>}
            <span className={cn('ml-1 text-[13px] tabular-nums text-brand-main-400')}>{count}</span>
        </div>
    )
}

/** An empty list, in the list's place. */
const EmptyCard = ListEmpty

/** The scrolling body every tab sits in. */
function TabBody({ children }: { children: ReactNode }) {
    return (
        <div className="flex-1 min-h-0 overflow-y-auto scrollbar-macos">{children}</div>
    )
}

function LoadError({ error, onRetry }: { error: unknown; onRetry: () => unknown }) {
    return (
        <FeatureGatedError
            error={error}
            onRetry={onRetry}
            featureKey={FeatureKey.ALERTS}
            featureName="Alerts"
            description="Alert evaluation and routing for production monitoring."
        />
    )
}

// ─── Rules Tab ───────────────────────────────────────────────────────

function RulesTab({
    category,
    onClearCategory,
    onAddBuiltins,
    onCreateRule,
}: {
    category: string | undefined
    onClearCategory: () => void
    onAddBuiltins: () => void
    onCreateRule: () => void
}) {
    const [editRule, setEditRule] = useState<AlertRule | null>(null)
    const [targetsRule, setTargetsRule] = useState<AlertRule | null>(null)
    const [deleting, setDeleting] = useState<AlertRule | null>(null)
    const [addingTarget, setAddingTarget] = useState(false)
    const { data: rules, isLoading, error, refetch } = useAlertRules()
    const updateRule = useUpdateAlertRule()
    const deleteRuleMutation = useDeleteAlertRule()
    const { data: events } = useAlertEvents()
    const { data: targets } = useNotificationTargets()

    const firingRuleIds = useMemo(() => new Set(
        events?.filter(e => e.status === 1 || e.status === 2).map(e => e.alertRuleId) ?? []
    ), [events])

    const shown = useMemo(() => {
        const all = rules ?? []
        return category ? all.filter(r => ruleCategory(r) === category) : all
    }, [rules, category])
    const issueRules = useMemo(() => sortIssueRules(shown), [shown])
    const metricRules = useMemo(() => shown.filter(r => !isIssueRule(r)), [shown])

    if (isLoading) {
        return (
            <TabBody>
                {/* The first group's head, so the list does not move when it loads. */}
                <div className="flex h-[48px] items-end px-4 pb-3" aria-hidden>
                    <SkelLine className="w-16" />
                </div>
                <SkelRows count={6} label="Loading alert rules" lead="tile" lines={2} trail="icon" flush className="border-y border-brand-main-600/60" />
            </TabBody>
        )
    }
    if (error) return <LoadError error={error} onRetry={refetch} />

    const handleDelete = async (rule: AlertRule) => {
        try {
            await deleteRuleMutation.mutateAsync(rule.id)
            setDeleting(null)
            toast.success('Alert rule deleted')
        } catch {
            toast.error('Failed to delete alert rule')
        }
    }

    const handleToggleEnabled = async (rule: AlertRule) => {
        try {
            await updateRule.mutateAsync({ id: rule.id, enabled: !rule.enabled })
            toast.success(`${rule.name} ${rule.enabled ? 'off' : 'on'}`)
        } catch (error) {
            if (showAlertPlanError(error, 'rule')) return
            toast.error('Failed to update alert rule')
        }
    }

    const seedButton = (
        <Button variant="outline" size="sm" onClick={onAddBuiltins}>
            <Zap className="size-3.5" />
            Add built-in rules
        </Button>
    )
    const noTargets = targets !== undefined && targets.length === 0 && (rules?.length ?? 0) > 0
    const row = (rule: AlertRule) => (
        <RuleRow
            key={rule.id}
            rule={rule}
            firing={firingRuleIds.has(rule.id)}
            busy={updateRule.isPending}
            onToggle={() => handleToggleEnabled(rule)}
            onEdit={() => setEditRule(rule)}
            onEditTargets={() => setTargetsRule(rule)}
            onDelete={() => setDeleting(rule)}
        />
    )

    return (
        <TabBody>
            {noTargets && (
                <p className="flex flex-wrap items-center gap-x-2 px-4 py-2 text-xs text-warning bg-warning-surface es-rule-b">
                    Add a destination to receive notifications from your rules.
                    <button type="button" onClick={() => setAddingTarget(true)} className="font-medium underline-offset-2 hover:underline">
                        Add a destination
                    </button>
                </p>
            )}

            {!rules?.length ? (
                <EmptyCard icon="lucide:bell" title="No alert rules yet" action={<Button onClick={onCreateRule}>Create alert rule</Button>}>
                    Create your own, or add the built-in rules for error rate, latency and cost from the menu beside it.
                </EmptyCard>
            ) : !shown.length ? (
                <EmptyCard
                    icon="lucide:filter"
                    title="No rules in this category"
                    action={<Button variant="outline" size="sm" onClick={onClearCategory}>Show all rules</Button>}
                />
            ) : (
                <>
                    {issueRules.length > 0 && (
                        <section>
                            <GroupHead
                                title="Issues"
                                count={issueRules.length}
                                info="Built in. Ignored and snoozed issues never notify, and each notification is added to the issue's timeline."
                            />
                            <ul className={LIST_CLASS}>{issueRules.map(row)}</ul>
                        </section>
                    )}
                    {metricRules.length > 0 && (
                        <section>
                            <GroupHead title="Metrics" count={metricRules.length} />
                            <ul className={LIST_CLASS}>{metricRules.map(row)}</ul>
                        </section>
                    )}
                    {!category && metricRules.length === 0 && (
                        <section>
                            <GroupHead title="Metrics" count={0} />
                            <EmptyCard icon="lucide:gauge" title="No metric rules yet" action={seedButton}>
                                Start from the built-in rules for error rate, latency and cost, or create your own.
                            </EmptyCard>
                        </section>
                    )}
                </>
            )}

            <AlertRuleSheet
                mode="edit"
                rule={editRule ?? undefined}
                open={editRule !== null}
                onOpenChange={(open) => { if (!open) setEditRule(null) }}
            />
            <IssueTargetsDialog rule={rules?.find(rule => rule.id === targetsRule?.id) ?? targetsRule} onOpenChange={(open) => { if (!open) setTargetsRule(null) }} />
            <NotificationTargetSheet mode="create" open={addingTarget} onOpenChange={setAddingTarget} />

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete alert rule</DialogTitle>
                    <DialogDescription className="text-brand-main-100">
                        Delete <strong className="text-brand-main-50">{deleting?.name}</strong>? Its alert history goes with it.
                    </DialogDescription>
                    <div className="flex justify-end gap-3 mt-4">
                        <Button variant="outline" onClick={() => setDeleting(null)} disabled={deleteRuleMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                            onClick={() => deleting && handleDelete(deleting)}
                            disabled={deleteRuleMutation.isPending}
                        >
                            {deleteRuleMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </TabBody>
    )
}

function RuleRow({
    rule,
    firing,
    busy,
    onToggle,
    onEdit,
    onEditTargets,
    onDelete,
}: {
    rule: AlertRule
    firing: boolean
    busy: boolean
    onToggle: () => void
    onEdit: () => void
    onEditTargets: () => void
    onDelete: () => void
}) {
    const [thresholdOpen, setThresholdOpen] = useState(false)
    // The threshold popover opens once the menu has closed; opened from the
    // menu item itself, the menu handing focus back would dismiss it.
    const openThreshold = useRef(false)
    const issue = isIssueRule(rule)
    const category = ruleCategory(rule)
    const severity = severityLabel(rule.severity)
    const description = issue ? issueRuleSummary(rule.metric) : rule.description
    const trailing = (
        <div className="flex shrink-0 items-center gap-2">
            <Switch checked={rule.enabled} aria-label="Rule enabled" disabled={busy} onCheckedChange={onToggle} />
            <RowMenu
                label="Rule actions"
                onCloseAutoFocus={(e) => {
                    if (!openThreshold.current) return
                    openThreshold.current = false
                    e.preventDefault()
                    setThresholdOpen(true)
                }}
            >
                {issue ? (
                    <>
                        {rule.metric === 'issue.spike' && (
                            <RowMenuItem icon="lucide:sliders-horizontal" label="Edit threshold" onSelect={() => { openThreshold.current = true }} />
                        )}
                        <RowMenuItem icon="lucide:send" label="Edit destinations" onSelect={onEditTargets} />
                    </>
                ) : (
                    <>
                        <RowMenuItem icon="lucide:pencil" label="Edit" onSelect={onEdit} />
                        <RowMenuItem icon="lucide:trash-2" label="Delete" onSelect={onDelete} danger />
                    </>
                )}
            </RowMenu>
        </div>
    )
    return (
        <li className="flex min-h-12 items-center gap-3 px-4 py-1.5">
            <RuleIcon icon={CATEGORY_ICON[category] ?? 'lucide:bell'} className={cn(firing && 'text-danger')} />
            <div className="min-w-0 flex-1">
                <p className="text-sm">
                    <Sentence segs={ruleSentence(rule)} />
                </p>
                <Meta
                    parts={[
                        firing && <span className="text-danger">Firing</span>,
                        // The issue sentences already say what the rule is, and
                        // their group head already says "Issues".
                        !issue && <span className="text-brand-main-200">{rule.name}</span>,
                        <span className={SEVERITY_TONE[severity]}>{severity}</span>,
                        !issue && category,
                        description,
                    ]}
                />
            </div>
            {rule.metric === 'issue.spike' ? (
                <SpikeThresholdPopover rule={rule} open={thresholdOpen} onOpenChange={setThresholdOpen}>
                    {trailing}
                </SpikeThresholdPopover>
            ) : (
                trailing
            )}
        </li>
    )
}

// ─── History Tab ─────────────────────────────────────────────────────

const SEVERITY_ICON: Record<string, string> = {
    critical: 'lucide:siren',
    warning: 'lucide:bell-ring',
    info: 'lucide:bell',
}

function HistoryTab({ status, onClearStatus }: { status: EventStatus | undefined; onClearStatus: () => void }) {
    const { data: events, isLoading, error, refetch } = useAlertEvents()
    const acknowledgeAlert = useAcknowledgeAlert()
    const resolveAlert = useResolveAlert()

    const filteredEvents = useMemo(() => {
        if (!events) return []
        if (!status) return events
        return events.filter(e => statusStr(e.status) === status)
    }, [events, status])

    if (isLoading) {
        return (
            <TabBody>
                <SkelRows count={6} label="Loading alert history" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
            </TabBody>
        )
    }
    if (error) return <LoadError error={error} onRetry={refetch} />

    return (
        <TabBody>
            {!events?.length ? (
                <EmptyCard icon="lucide:bell" title="No alerts have fired yet">
                    When a rule fires, it shows here with its value and what was done about it.
                </EmptyCard>
            ) : !filteredEvents.length ? (
                <EmptyCard
                    icon="lucide:filter"
                    title={`No ${status} alerts`}
                    action={<Button variant="outline" size="sm" onClick={onClearStatus}>Show all alerts</Button>}
                />
            ) : (
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                    {filteredEvents.map(event => (
                        <HistoryRow
                            key={event.id}
                            event={event}
                            onAcknowledge={() => acknowledgeAlert.mutate(event.id)}
                            onResolve={() => resolveAlert.mutate(event.id)}
                        />
                    ))}
                </ul>
            )}
        </TabBody>
    )
}

function HistoryRow({ event, onAcknowledge, onResolve }: {
    event: AlertEvent
    onAcknowledge: () => void
    onResolve: () => void
}) {
    const status = statusStr(event.status)
    const severity = severityLabel(event.severity)
    // Issue alerts are one-shot notifications, stored resolved: they read as
    // sent, with the issue they are about.
    const summary = event.subject.startsWith('issue_summary:')
    const issueHeadline = summary ? 'Burst summary' : event.issueFingerprint ? issueEventHeadline(event.subject) : ''
    const sentence: Seg[] = issueHeadline
        ? event.issueFingerprint
            ? [strong(event.alertRuleName || issueHeadline), plain(' sent for issue '), strong(event.issueFingerprint.slice(0, 8)), plain(` at ${issueEventCount(event.metricValue)}`)]
            : [strong(issueHeadline), plain(': '), strong(`${event.metricValue} more ${event.metricValue === 1 ? 'issue' : 'issues'}`)]
        : [strong(event.alertRuleName || 'Unknown rule'), plain(' fired at '), strong(formatValue(event.metricValue)), plain(` (threshold ${formatValue(event.threshold)})`)]
    const state = issueHeadline
        ? event.notificationCount > 0 ? 'sent' : 'not sent'
        : status === 'firing'
            ? <span className="text-danger">firing</span>
            : status === 'acknowledged'
                ? <>acknowledged {event.acknowledgedAt && <RelativeTime value={event.acknowledgedAt} />}</>
                : <>resolved {event.resolvedAt && <RelativeTime value={event.resolvedAt} />}</>
    const canAct = !issueHeadline && (status === 'firing' || status === 'acknowledged')

    return (
        <li className="flex min-h-12 items-center gap-3 px-4 py-1.5">
            <RuleIcon icon={SEVERITY_ICON[severity] ?? 'lucide:bell'} className={SEVERITY_TONE[severity]} />
            <div className="min-w-0 flex-1">
                <p className="text-sm">
                    <Sentence segs={sentence} />
                </p>
                <Meta
                    parts={[
                        <span className="tabular-nums"><RelativeTime value={event.firedAt} /></span>,
                        state,
                        event.notificationCount > 1 && `notified ${event.notificationCount}×`,
                    ]}
                />
            </div>
            {(canAct || event.issueFingerprint) && (
                <RowMenu label="Alert actions">
                    {status === 'firing' && !issueHeadline && (
                        <RowMenuItem icon="lucide:eye" label="Acknowledge" onSelect={onAcknowledge} />
                    )}
                    {canAct && <RowMenuItem icon="lucide:circle-check" label="Resolve" onSelect={onResolve} />}
                    {event.issueFingerprint && (
                        <DropdownMenuItem asChild className="gap-2 text-[13px]">
                            <Link to={issuePath(event.issueFingerprint)}>
                                <Iconify.Icon icon="lucide:arrow-right" className="size-3.5" />
                                Open issue
                            </Link>
                        </DropdownMenuItem>
                    )}
                </RowMenu>
            )}
        </li>
    )
}

function formatValue(n: number): string {
    return Number.isInteger(n) ? String(n) : n.toFixed(2)
}

// ─── Targets Tab ─────────────────────────────────────────────────────

function webhookHost(url: string): string {
    try {
        return new URL(url).host
    } catch {
        return 'a webhook'
    }
}

function TargetsTab() {
    const navigate = Route.useNavigate()
    const [editTarget, setEditTarget] = useState<NotificationTarget | null>(null)
    const [deleting, setDeleting] = useState<NotificationTarget | null>(null)
    const [creating, setCreating] = useState(false)
    const { data: targets, isLoading, error, refetch } = useNotificationTargets()
    const { data: channels } = useChannels({}, targets?.some(t => t.targetType === NotificationTargetType.CHANNEL) ?? false)
    const updateTarget = useUpdateNotificationTarget()
    const deleteTargetMutation = useDeleteNotificationTarget()
    const testTarget = useTestNotificationTarget()
    const orgId = useOrganizationId()

    if (isLoading) {
        return (
            <TabBody>
                <SkelRows count={3} label="Loading notification targets" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
            </TabBody>
        )
    }
    if (error) return <LoadError error={error} onRetry={refetch} />

    const handleToggleEnabled = async (target: NotificationTarget) => {
        try {
            await updateTarget.mutateAsync({ id: target.id, enabled: !target.enabled })
            toast.success(`${target.name} ${target.enabled ? 'off' : 'on'}`)
            clearRefusedTargetKind(target.targetType, orgId)
        } catch (error) {
            // Every update is checked against the plan, so a kind the plan
            // dropped (after a downgrade) refuses even this toggle.
            noteRefusedTargetKind(error, target.targetType, NotificationTargetType.EMAIL, orgId)
            if (showAlertPlanError(error, 'target')) return
            toast.error('Failed to update notification target')
        }
    }

    const handleDelete = async (target: NotificationTarget) => {
        try {
            await deleteTargetMutation.mutateAsync(target.id)
            setDeleting(null)
            toast.success('Notification target deleted')
        } catch {
            toast.error('Failed to delete notification target')
        }
    }

    const handleTest = async (id: string) => {
        try {
            const result = await testTarget.mutateAsync(id)
            if (result.success) toast.success('Test notification sent')
            else toast.error(`Test failed: ${result.message}`)
        } catch {
            toast.error('Failed to send test notification')
        }
    }

    return (
        <TabBody>
            {!targets?.length ? (
                <EmptyCard
                    icon="lucide:send"
                    title="No destinations yet"
                    action={<Button onClick={() => setCreating(true)}>New destination</Button>}
                >
                    Choose a destination to receive alerts from your rules.
                </EmptyCard>
            ) : (
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')}>
                    {targets.map(target => {
                        // A target keeps the fields of a kind it was switched away
                        // from, so the kind decides which one names the destination.
                        const provider = destinationFor(target.targetType)
                        const isChannel = target.targetType === NotificationTargetType.CHANNEL
                        const channel = isChannel && target.channelConfigId ? channels?.find(c => c.id === target.channelConfigId) : undefined
                        const plat = channel?.platform ? PLATFORM_ICONS[channel.platform] : undefined
                        const emails = target.targetType === NotificationTargetType.EMAIL ? summarizeAddresses(target.emailAddresses ?? []) : null
                        const destination: Seg[] = channel
                            ? [plain(' to '), strong(channel.name), plain(plat ? ` on ${plat.label}` : '')]
                            : target.targetType === NotificationTargetType.WEBHOOK && target.webhookUrl
                                ? [plain(' to '), strong(webhookHost(target.webhookUrl))]
                                : emails
                                    ? [plain(' to '), strong(emails.first)]
                                    : []
                        return (
                            <li key={target.id} className="flex min-h-12 items-center gap-3 px-4 py-1.5">
                                <RuleIcon icon={plat?.icon ?? provider?.icon ?? 'lucide:send'} />
                                <div className="min-w-0 flex-1">
                                    <p className="flex min-w-0 items-baseline gap-1.5 text-sm">
                                        <Sentence segs={[strong(target.name), ...destination]} className="min-w-0 truncate" />
                                        {emails && emails.more > 0 && (
                                            <span
                                                className={cn('shrink-0 font-mono text-xs tabular-nums', MUTED_TEXT_CLASS)}
                                            >
                                                +{emails.more}<span className="sr-only"> recipients: {target.emailAddresses.slice(1).join(', ')}</span>
                                            </span>
                                        )}
                                    </p>
                                    <Meta
                                        parts={[
                                            plat?.label ?? targetTypeLabel(target.targetType),
                                            `${capitalize(severityLabel(target.minSeverity))} and above`,
                                            !target.enabled && 'off',
                                        ]}
                                    />
                                </div>
                                <div className="flex shrink-0 items-center gap-2">
                                    <Switch
                                        checked={target.enabled}
                                        aria-label="Target enabled"
                                        disabled={updateTarget.isPending}
                                        onCheckedChange={() => handleToggleEnabled(target)}
                                    />
                                    <RowMenu label="Target actions">
                                        <RowMenuItem icon="lucide:pencil" label="Edit" onSelect={() => setEditTarget(target)} />
                                        <RowMenuItem icon="lucide:zap" label="Send a test" onSelect={() => handleTest(target.id)} />
                                        {provider && !isChannel && <RowMenuItem icon="lucide:plug" label="Open in Integrations"
                                            onSelect={() => navigate({ to: '/settings/integrations', search: { integration: provider.id } })} />}
                                        <RowMenuItem icon="lucide:trash-2" label="Delete" onSelect={() => setDeleting(target)} danger />
                                    </RowMenu>
                                </div>
                            </li>
                        )
                    })}
                </ul>
            )}

            <NotificationTargetSheet mode="create" open={creating} onOpenChange={setCreating} />
            <NotificationTargetSheet
                mode="edit"
                target={editTarget ?? undefined}
                open={editTarget !== null}
                onOpenChange={(open) => { if (!open) setEditTarget(null) }}
            />

            <Dialog open={deleting !== null} onOpenChange={(open) => !open && setDeleting(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete notification target</DialogTitle>
                    <DialogDescription className="text-brand-main-100">
                        Delete <strong className="text-brand-main-50">{deleting?.name}</strong>? Rules that send to it stop sending there.
                    </DialogDescription>
                    <div className="flex justify-end gap-3 mt-4">
                        <Button variant="outline" onClick={() => setDeleting(null)} disabled={deleteTargetMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                            onClick={() => deleting && handleDelete(deleting)}
                            disabled={deleteTargetMutation.isPending}
                        >
                            {deleteTargetMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </TabBody>
    )
}
