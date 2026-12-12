import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { RelativeTime } from '@everstack/admin-core'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
// Where alerts go: one row per severity with who hears about it, the rules
// that reach nobody with the reason and a one-click fix, and the
// destinations no rule uses. A destination opens in place from its chip.
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { SkelLine } from '@everstack/ui/rows'
import { NotificationTargetSheet } from '@/components/observability/alerts/destination-sheet'
import { destinationFor, destinations as KINDS } from '@/components/observability/alerts/destinations'
import {
  useDeleteNotificationTarget,
  useOrganizationId,
  useUpdateNotificationTarget,
} from '@/hooks/observability/use-alerts'
import { clearRefusedTargetKind, noteRefusedTargetKind, showAlertPlanError } from '@/lib/alert-plan-error'
import { PrimaryAction, QUIET_BUTTON, QUIET_ICON_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { NotificationTargetType, type NotificationTarget } from '@/server/alerts'
import { cn } from '@/lib/utils'
import {
  SEVERITY,
  destinationDetail,
  type Gap,
  type Routing,
  type RoutingTarget,
  type Suggestion,
} from './alert-routing'
import { Chip, ChipSkeletons, Finding, MIN_SEVERITY_OPTIONS, MetaSkeleton, Row, Section, SeverityLead, ago, joinNames, plural, severityLabel, shortDate, takesPhrase } from './parts'
import { toRoutingEvent, toRoutingRule, toRoutingTarget, useAlertRoutingData, useRuleLinker } from './use-alert-routing'
import { AddDestinationPanel } from './add-destination-panel'
import { TestResultLine, safeErrorMessage, testEffect, useSendTest, type TestResult } from './destination-test'

const { Popover, PopoverTrigger, PopoverContent, Switch, Select, SelectTrigger, SelectValue, SelectContent, SelectItem } = ui

const ALERT_RULES_LINK = (
  <Link to="/observability/alerts" search={{ tab: 'rules' } as never} className={QUIET_BUTTON}>
    Alert rules
    <Iconify.Icon icon="lucide:arrow-up-right" aria-hidden />
  </Link>
)

function kindIcon(type: number) {
  return destinationFor(type)?.icon ?? 'lucide:bell'
}

/**
 * Where a destination points, without the secret: the webhook's host, the
 * number of email recipients. Native credentials never come back from the
 * server, so their kind is all there is to say.
 */
export function destinationWhere(target: NotificationTarget): string {
  const kind = destinationFor(target.targetType)?.label ?? 'Destination'
  if (target.targetType === NotificationTargetType.WEBHOOK && target.webhookUrl) {
    try {
      return `${kind} · ${new URL(target.webhookUrl).host}`
    } catch {
      return kind
    }
  }
  if (target.targetType === NotificationTargetType.EMAIL) return `${kind} · ${plural(target.emailAddresses.length, 'recipient')}`
  return kind
}

// ─── Section states ──────────────────────────────────────────────────

export function AlertsSkeleton() {
  return (
    <Section
      id="alerts"
      label="Alerts"
      headline={<SkelLine className="mt-1.5 h-2.5 w-80 max-w-full" />}
      actions={<>{ALERT_RULES_LINK}<PageTabsTrailing><PrimaryAction compact label="Add destination" onClick={() => {}} disabled /></PageTabsTrailing></>}
    >
      <div aria-busy="true" aria-label="Loading where alerts go">
        {[SEVERITY.CRITICAL, SEVERITY.WARNING, SEVERITY.INFO].map((s, i) => (
          <Row key={s} lead={<SeverityLead severity={s} />} count={<SkelLine className="h-2 w-10" />} meta={i < 2 ? <MetaSkeleton /> : null}>
            <ChipSkeletons widths={i === 0 ? ['w-28', 'w-24', 'w-24'] : i === 1 ? ['w-24', 'w-24'] : ['w-32']} />
          </Row>
        ))}
      </div>
    </Section>
  )
}

/** Alerts are not on the plan: one calm line, never an error. */
export function AlertsPlan({ isCE, upgradeUrl }: { isCE: boolean; upgradeUrl: string }) {
  const external = /^https?:/.test(upgradeUrl)
  return (
    <Section
      id="alerts"
      label="Alerts"
      headline={<span className="font-normal text-brand-main-200">Alerts are not included in {isCE ? 'the Community plan' : 'your plan'}.</span>}
      actions={
        external ? (
          <Button variant="outline" size="sm" className="h-7" onClick={() => window.open(upgradeUrl, '_blank', 'noopener,noreferrer')}>See plans</Button>
        ) : (
          <Button asChild variant="outline" size="sm" className="h-7"><Link to="/settings/billing" search={{ upgrade_success: false, plan: undefined }}>See plans</Link></Button>
        )
      }
    >
      <div className="flex items-start gap-3 border-t border-[var(--es-edge)] px-4 py-3 text-[13px] text-brand-main-300">
        <Iconify.Icon icon="lucide:lock" aria-hidden className="mt-0.5 size-4 shrink-0 text-brand-main-400" />
        <p>Alert rules and destinations start on the Build plan. Nothing is sent from this workspace today, and there is nothing to connect here until then.</p>
      </div>
    </Section>
  )
}

function AlertsError({ error, onRetry, retrying }: { error: unknown; onRetry: () => void; retrying: boolean }) {
  return (
    <Section id="alerts" label="Alerts" headline={<span className="font-normal text-brand-main-200">Couldn’t load where your alerts go.</span>} actions={ALERT_RULES_LINK}>
      <div role="alert" className="flex flex-wrap items-center gap-3 border-t border-[var(--es-edge)] px-4 py-3">
        <Iconify.Icon icon="lucide:circle-alert" aria-hidden className="size-4 shrink-0 text-danger" />
        <p className="min-w-0 flex-1 basis-60 text-[13px] text-brand-main-200">
          The alerts service didn’t answer, so this view can’t show where alerts go. <span className="text-brand-main-400">{safeErrorMessage(error)}</span>
        </p>
        <Button variant="outline" size="sm" className="h-7" disabled={retrying} onClick={onRetry}>
          <Iconify.Icon icon="lucide:refresh-cw" aria-hidden className={cn('size-3.5', retrying && 'animate-spin')} />
          {retrying ? 'Trying again…' : 'Try again'}
        </Button>
      </div>
    </Section>
  )
}

// ─── The live section ────────────────────────────────────────────────

/**
 * Alerts that are on the plan. `adding` is the Add destination panel's
 * state from the page's URL: undefined closed, 0 choosing a kind, or the
 * kind it opened on.
 */
export function AlertsLive({ adding, onAdding }: { adding: number | undefined; onAdding: (kind: number | undefined) => void }) {
  const data = useAlertRoutingData()
  const [tests, setTests] = useState<Record<string, TestResult>>({})
  const [editing, setEditing] = useState<NotificationTarget>()
  const recordTest = (id: string, result: TestResult) => setTests((prev) => ({ ...prev, [id]: result }))

  const panel = adding !== undefined && data.rules.data && data.targets.data && (
    <AddDestinationPanel
      initialKind={adding || undefined}
      rules={data.rules.data}
      targets={data.targets.data}
      onClose={() => onAdding(undefined)}
    />
  )

  if (data.loading) return <AlertsSkeleton />
  if (data.error) {
    // A plan refusal the license did not predict is shown as the plan.
    if (data.offPlan) return <AlertsPlan isCE={false} upgradeUrl="/settings/billing" />
    return <AlertsError error={data.error} onRetry={data.retry} retrying={data.rules.isFetching || data.targets.isFetching} />
  }
  const routing = data.routing!
  const targetsById = new Map((data.targets.data ?? []).map((t) => [t.id, t]))

  if (routing.destinations.length === 0) {
    return (
      <>
        <AlertsEmpty routing={routing} onAdd={onAdding} />
        {panel}
      </>
    )
  }

  const ctx: RowContext = {
    routing,
    targetsById,
    rules: data.rules.data ?? [],
    events: data.events.data ?? [],
    tests,
    recordTest,
    onEdit: setEditing,
    onAdd: () => onAdding(0),
  }

  return (
    <>
      <Section
        id="alerts"
        label="Alerts"
        headline={
          <>
            <strong>{plural(routing.destinations.length, 'destination')}</strong> configured.{' '}
            {routing.unroutedCount > 0 ? (
              <span><strong>{plural(routing.unroutedCount, 'rule')}</strong> {routing.unroutedCount === 1 ? 'has' : 'have'} no route.</span>
            ) : routing.enabledRuleCount > 0 ? (
              <span className="font-normal text-brand-main-200">Every rule reaches someone.</span>
            ) : (
              <span className="font-normal text-brand-main-200">No alert rule is on.</span>
            )}
          </>
        }
        actions={
          <>
            {ALERT_RULES_LINK}
            <PageTabsTrailing><PrimaryAction compact label="Add destination" onClick={() => onAdding(0)} /></PageTabsTrailing>
          </>
        }
      >
        {routing.rows.map((row) => (
          <SeverityRowView key={row.severity} row={row} ctx={ctx} />
        ))}
        {routing.unused.length > 0 && <UnusedRow ctx={ctx} />}
      </Section>
      {panel}
      <NotificationTargetSheet
        mode="edit"
        target={editing}
        open={!!editing}
        onOpenChange={(open) => !open && setEditing(undefined)}
      />
    </>
  )
}

function AlertsEmpty({ routing, onAdd }: { routing: Routing; onAdd: (kind: number) => void }) {
  const silent = routing.unroutedCount
  return (
    <Section
      id="alerts"
      label="Alerts"
      headline={
        <>
          {silent > 0 && silent === routing.enabledRuleCount ? 'Alerts reach nobody yet.' : 'No alert destinations yet.'}{' '}
          {silent > 0 && (
            <span className="font-normal text-brand-main-200">
              {silent === 1 ? '1 rule is on and fires silently.' : `${silent} rules are on and fire silently.`}
            </span>
          )}
        </>
      }
      actions={<>{ALERT_RULES_LINK}<PageTabsTrailing><PrimaryAction compact label="Add destination" onClick={() => onAdd(0)} /></PageTabsTrailing></>}
    >
      <div className="px-4 pb-5">
        <p className="mb-3 text-[13px] text-brand-main-300">Pick where your team already is. You can add more places later.</p>
        <div className="flex flex-wrap gap-2">
          {KINDS.map((kind) => (
            <Button key={kind.id} className="h-7" variant="outline" onClick={() => onAdd(kind.type)}>
              <Iconify.Icon icon={kind.icon} aria-hidden className="size-4" />
              {kind.label}
            </Button>
          ))}
        </div>
      </div>
    </Section>
  )
}

// ─── Rows ────────────────────────────────────────────────────────────

type RowContext = {
  routing: Routing
  targetsById: Map<string, NotificationTarget>
  rules: Parameters<typeof toRoutingRule>[0][]
  events: Parameters<typeof toRoutingEvent>[0][]
  tests: Record<string, TestResult>
  recordTest: (id: string, result: TestResult) => void
  onEdit: (target: NotificationTarget) => void
  onAdd: () => void
}

function SeverityRowView({ row, ctx }: { row: Routing['rows'][number]; ctx: RowContext }) {
  const count = row.ruleCount === 0 ? 'No rules' : plural(row.ruleCount, 'rule')
  const reachesNobody = row.ruleCount > 0 && row.receivers.length === 0 && row.channelReceivers === 0
  return (
    <Row
      lead={<SeverityLead severity={row.severity} />}
      count={
        <>
          {count}
          {row.offRuleCount > 0 && <span className="text-brand-main-450"> · {row.offRuleCount} off</span>}
        </>
      }
      meta={row.lastFiredAt ? <>Last fired <RelativeTime value={row.lastFiredAt} /></> : null}
      findings={row.gaps.length > 0 ? row.gaps.map((gap, i) => <GapView key={i} gap={gap} ctx={ctx} />) : undefined}
    >
      {row.ruleCount === 0 ? (
        <span className="text-[13px] text-brand-main-400">Nothing fires at this level.</span>
      ) : reachesNobody ? (
        <span className="text-[13px] text-warning">Reaches nobody.</span>
      ) : (
        <>
          <Iconify.Icon icon="lucide:arrow-right" aria-hidden className="mr-0.5 size-3.5 text-brand-main-400 max-md:hidden" />
          {row.receivers.map((t) => (
            <DestinationChip key={t.id} target={t} ctx={ctx} />
          ))}
          {row.channelReceivers > 0 && (
            <span className="text-xs text-brand-main-400">
              {row.receivers.length > 0 ? 'and ' : ''}
              {plural(row.channelReceivers, 'agent channel')}
            </span>
          )}
        </>
      )}
    </Row>
  )
}

function UnusedRow({ ctx }: { ctx: RowContext }) {
  return (
    <Row lead={<span className="font-normal text-brand-main-300">Not in use</span>}>
      <div className="w-full space-y-1.5">
        {ctx.routing.unused.map((t) => (
          <UnusedLine key={t.id} target={t} ctx={ctx} />
        ))}
      </div>
    </Row>
  )
}

function UnusedLine({ target, ctx }: { target: RoutingTarget; ctx: RowContext }) {
  const del = useDeleteNotificationTarget()
  const [confirming, setConfirming] = useState(false)
  const kind = destinationFor(target.targetType)?.label ?? 'Destination'
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1.5">
      <DestinationChip target={target} ctx={ctx} meta={`${kind}${target.enabled ? '' : ', off'}`} />
      <span className="min-w-0 flex-1 text-[13px] text-brand-main-400">No rule sends to it.</span>
      {confirming ? (
        <span className="flex items-center gap-1.5">
          <Button
            size="sm" className="h-7"
            variant="destructive"
            disabled={del.isPending}
            onClick={() =>
              del.mutate(target.id, {
                onSuccess: () => toast.success('Destination deleted'),
                onError: (e) => toast.error(`Could not delete it: ${safeErrorMessage(e)}`),
              })
            }
          >
            {del.isPending ? 'Deleting…' : 'Delete'}
          </Button>
          <Button size="sm" className="h-7" variant="ghost" onClick={() => setConfirming(false)}>Cancel</Button>
        </span>
      ) : (
        <RowMenu label="Destination actions">
          <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setConfirming(true)} />
        </RowMenu>
      )}
    </div>
  )
}

// ─── Gaps and their fixes ────────────────────────────────────────────

function Strong({ children }: { children: ReactNode }) {
  return <strong data-ph-mask="" className="font-medium text-brand-main-50">{children}</strong>
}

function suggestionNote(fix: Suggestion | undefined) {
  if (!fix || fix.usedBy === 0) return undefined
  return `${fix.usedBy} of your ${plural(fix.ruleCount, 'rule')} already send there.`
}

function GapView({ gap, ctx }: { gap: Gap; ctx: RowContext }) {
  const link = useRuleLinker()
  const update = useUpdateNotificationTarget()
  const orgId = useOrganizationId()
  const [pending, setPending] = useState(false)

  const rules = gap.kind === 'no-destination' ? gap.rules : [gap.rule]
  const names = rules.map((r) => <Strong key={r.id}>{r.name}</Strong>)

  async function send(fix: Suggestion) {
    setPending(true)
    try {
      const results = await link(rules.map((r) => r.id), fix.target.id, (id) => rules.find((r) => r.id === id)?.targetIds)
      const failed = results.filter((r) => !r.ok)
      if (failed.length === 0) toast.success(`${plural(rules.length, 'rule')} now ${rules.length === 1 ? 'sends' : 'send'} to ${fix.target.name}`)
      else {
        const first = failed[0]
        toast.error(`${plural(failed.length, 'rule')} could not be linked`, {
          description: !first.ok ? safeErrorMessage(first.error) : undefined,
        })
      }
    } finally {
      setPending(false)
    }
  }

  async function turnOn(target: RoutingTarget) {
    setPending(true)
    try {
      await update.mutateAsync({ id: target.id, enabled: true })
      clearRefusedTargetKind(target.targetType, orgId)
      toast.success(`${target.name} is on`)
    } catch (error) {
      noteRefusedTargetKind(error, target.targetType, NotificationTargetType.EMAIL, orgId)
      if (!showAlertPlanError(error, 'target')) toast.error(`Could not turn it on: ${safeErrorMessage(error)}`)
    } finally {
      setPending(false)
    }
  }

  const fixButton = (fix: Suggestion | undefined, verb: 'Send to' | 'Also send to') =>
    fix ? (
      <Button size="sm" className="h-7" variant="outline" disabled={pending} onClick={() => void send(fix)}>
        {pending ? 'Linking…' : <span>{verb} <span data-ph-mask="">{fix.target.name}</span></span>}
      </Button>
    ) : (
      <Button size="sm" className="h-7" variant="outline" onClick={ctx.onAdd}>Add destination</Button>
    )

  if (gap.kind === 'no-destination') {
    return (
      <Finding note={suggestionNote(gap.fix)} actions={fixButton(gap.fix, 'Send to')}>
        {joinNames(names)} {rules.length === 1 ? 'has' : 'have'} no destination.
      </Finding>
    )
  }
  const listed = joinNames(gap.targets.map((t) => <Strong key={t.id}>{t.name}</Strong>))
  const only = gap.targets.length === 1 ? 'only goes to' : 'goes to'
  if (gap.kind === 'below-minimum') {
    const strict = gap.targets.length === 1 ? `which takes ${takesPhrase(gap.targets[0].minSeverity)}` : `which take a higher severity only`
    return (
      <Finding note={suggestionNote(gap.fix)} actions={fixButton(gap.fix, 'Also send to')}>
        {names[0]} {only} {listed}, {strict}. It is a {severityLabel(gap.rule.severity).toLowerCase()}.
      </Finding>
    )
  }
  if (gap.kind === 'destinations-off') {
    return (
      <Finding
        note={gap.turnOn ? undefined : suggestionNote(gap.fix)}
        actions={
          gap.turnOn ? (
            <Button size="sm" className="h-7" variant="outline" disabled={pending} onClick={() => void turnOn(gap.turnOn!)}>
              {pending ? 'Turning on…' : <span>Turn on <span data-ph-mask="">{gap.turnOn.name}</span></span>}
            </Button>
          ) : (
            fixButton(gap.fix, 'Also send to')
          )
        }
      >
        {names[0]} {only} {listed}, which {gap.targets.length === 1 ? 'is' : 'are'} off.
      </Finding>
    )
  }
  return (
    <Finding note={suggestionNote(gap.fix)} actions={fixButton(gap.fix, 'Also send to')}>
      {names[0]} goes to {listed}, which are off or take a higher severity only.
    </Finding>
  )
}

// ─── One destination, opened in place ────────────────────────────────

function DestinationChip({ target, ctx, meta }: { target: RoutingTarget; ctx: RowContext; meta?: ReactNode }) {
  const [open, setOpen] = useState(false)
  const full = ctx.targetsById.get(target.id)
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger asChild>
        <Chip icon={kindIcon(target.targetType)} meta={meta} className={cn(!target.enabled && 'text-brand-main-300')}>
          {target.name}
        </Chip>
      </PopoverTrigger>
      <PopoverContent
        align="start"
        sideOffset={6}
        className="w-[min(400px,calc(100vw-2rem))] rounded-lg border-0 bg-[var(--es-raised-bg)] p-0 text-brand-main-50 shadow-[var(--es-shadow-floating)]"
      >
        {full && (
          <DestinationInspect
            target={full}
            ctx={ctx}
            onEdit={() => {
              setOpen(false)
              ctx.onEdit(full)
            }}
            onDeleted={() => setOpen(false)}
          />
        )}
      </PopoverContent>
    </Popover>
  )
}

function DestinationInspect({ target, ctx, onEdit, onDeleted }: { target: NotificationTarget; ctx: RowContext; onEdit: () => void; onDeleted: () => void }) {
  const update = useUpdateNotificationTarget()
  const del = useDeleteNotificationTarget()
  const orgId = useOrganizationId()
  const [confirmDelete, setConfirmDelete] = useState(false)
  const test = useSendTest(target.id, (r) => ctx.recordTest(target.id, r))
  const detail = destinationDetail(
    toRoutingTarget(target),
    ctx.rules.map(toRoutingRule),
    [...ctx.targetsById.values()].map(toRoutingTarget),
    ctx.events.map(toRoutingEvent),
  )
  const kind = destinationFor(target.targetType)?.label ?? 'Destination'
  const added = target.createdAt ? shortDate(new Date(Number(target.createdAt.seconds) * 1000)) : undefined

  async function save(patch: { enabled?: boolean; minSeverity?: number }, done: string) {
    try {
      await update.mutateAsync({ id: target.id, ...patch })
      clearRefusedTargetKind(target.targetType, orgId)
      toast.success(done)
    } catch (error) {
      noteRefusedTargetKind(error, target.targetType, NotificationTargetType.EMAIL, orgId)
      if (!showAlertPlanError(error, 'target')) toast.error(`Could not save it: ${safeErrorMessage(error)}`)
    }
  }

  return (
    <div className="text-[13px]">
      <div className="flex items-center gap-3 border-b border-[var(--es-edge)] p-3">
        <span className="grid size-9 shrink-0 place-items-center rounded-md bg-[var(--es-control-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
          <Iconify.Icon icon={kindIcon(target.targetType)} aria-hidden className="size-4" />
        </span>
        <div className="min-w-0 flex-1">
          <p data-ph-mask="" className="truncate font-medium text-brand-main-50">{target.name}</p>
          <p data-ph-mask="" className="truncate text-xs text-brand-main-400">{destinationWhere(target)}</p>
        </div>
        <Switch
          checked={target.enabled}
          disabled={update.isPending}
          aria-label="Destination on"
          onCheckedChange={(on) => void save({ enabled: on }, on ? 'Destination on' : 'Destination off')}
        />
      </div>
      <dl className="divide-y divide-[var(--es-edge)] px-3">
        <div className="flex items-center justify-between gap-3 py-2">
          <dt className="text-brand-main-300">Takes</dt>
          <dd>
            <Select value={String(target.minSeverity)} onValueChange={(v) => void save({ minSeverity: Number(v) }, 'Saved')}>
              <SelectTrigger aria-label="What this destination takes" className="h-7 w-auto gap-2 text-[13px]">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {MIN_SEVERITY_OPTIONS.map((o) => (
                  <SelectItem key={o.value} value={String(o.value)}>{o.label}</SelectItem>
                ))}
              </SelectContent>
            </Select>
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3 py-2">
          <dt className="text-brand-main-300">Rules</dt>
          <dd className="text-right text-brand-main-100">
            {detail.rules.length === 0 ? 'No rule sends here' : `${detail.rules.length} send${detail.rules.length === 1 ? 's' : ''} here`}
            {detail.belowMinimum.length > 0 && (
              <span className="text-warning">, {detail.belowMinimum.length} can’t be delivered</span>
            )}
          </dd>
        </div>
        <div className="flex items-center justify-between gap-3 py-2">
          <dt className="text-brand-main-300">Last fired</dt>
          <dd className="min-w-0 truncate text-right text-brand-main-100">
            {detail.lastEvent ? (
              <>
                <span data-ph-mask="">{detail.lastEvent.ruleName}</span>, {ago(detail.lastEvent.firedAt)}
              </>
            ) : (
              <span className="text-brand-main-400">Not in the latest events</span>
            )}
          </dd>
        </div>
        {added && (
          <div className="flex items-center justify-between gap-3 py-2">
            <dt className="text-brand-main-300">Added</dt>
            <dd className="text-brand-main-100">{added}</dd>
          </div>
        )}
      </dl>
      {detail.belowMinimum.length > 0 && (
        <p className="px-3 pb-2 text-xs text-brand-main-400">
          {joinNames(detail.belowMinimum.map((r) => <span key={r.id} data-ph-mask="">{r.name}</span>))} {detail.belowMinimum.length === 1 ? 'is' : 'are'} under what it takes.
        </p>
      )}
      <div className="space-y-2 border-t border-[var(--es-edge)] p-3">
        {confirmDelete ? (
          <div className="space-y-2">
            <p className="text-brand-main-200">
              Delete this destination?{' '}
              {detail.onlyRouteFor.length > 0 ? (
                <span className="text-warning">
                  {joinNames(detail.onlyRouteFor.map((r) => <span key={r.id} data-ph-mask="">{r.name}</span>))}{' '}
                  {detail.onlyRouteFor.length === 1 ? 'will reach nobody.' : 'will reach nobody.'}
                </span>
              ) : (
                'Every rule that sends here has another destination.'
              )}
            </p>
            <div className="flex gap-2">
              <Button
                size="sm" className="h-7"
                variant="destructive"
                disabled={del.isPending}
                onClick={() =>
                  del.mutate(target.id, {
                    onSuccess: () => {
                      toast.success('Destination deleted')
                      onDeleted()
                    },
                    onError: (e) => toast.error(`Could not delete it: ${safeErrorMessage(e)}`),
                  })
                }
              >
                {del.isPending ? 'Deleting…' : 'Delete'}
              </Button>
              <Button size="sm" className="h-7" variant="ghost" onClick={() => setConfirmDelete(false)}>Cancel</Button>
            </div>
          </div>
        ) : (
          <div className="flex items-center gap-2">
            <Button size="sm" className="h-7" variant="outline" disabled={test.pending} onClick={test.send}>
              <Iconify.Icon icon="lucide:zap" aria-hidden className="size-3.5" />
              {test.pending ? 'Sending…' : 'Send test'}
            </Button>
            <span className="min-w-0 flex-1 truncate text-xs text-brand-main-400">{testEffect(target.targetType)}</span>
            <button type="button" aria-label="Edit destination" className={QUIET_ICON_BUTTON} onClick={onEdit}>
              <Iconify.Icon icon="lucide:pencil" aria-hidden className="size-3.5" />
            </button>
            <button type="button" aria-label="Delete destination" className={QUIET_ICON_BUTTON} onClick={() => setConfirmDelete(true)}>
              <Iconify.Icon icon="lucide:trash-2" aria-hidden className="size-3.5" />
            </button>
          </div>
        )}
        <TestResultLine result={ctx.tests[target.id]} kind={kind} />
      </div>
    </div>
  )
}
