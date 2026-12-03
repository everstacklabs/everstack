import { useEffect, useState } from 'react'
import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { toast } from '@everstack/ui/components'
import { useNotificationTargets, useUpdateAlertRule } from '@/hooks/observability/use-alerts'
import type { AlertRule } from '@/server/alerts'
import { TargetMultiSelect } from '@/components/layout/topbar/routes/observability/alerts'
import { SPIKE_WINDOWS, issueRuleSummary, parseSpikeThreshold } from './issue-alerts'

const { Switch, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Input } = ui

const SWITCH_LABELS: Record<string, string> = {
  'issue.new': 'New issue alerts',
  'issue.regressed': 'Regressed issue alerts',
  'issue.spike': 'Spiking issue alerts',
}

const DEFAULT_SPIKE_THRESHOLD = 10
const DEFAULT_SPIKE_WINDOW = 3600

/**
 * The alerts page's issue alerts: one row per issue rule (new, regressed,
 * spike) with its switch, its targets and, for spikes, the threshold and
 * window. Changes save as they are made.
 */
export function IssueAlertsCard({ rules }: { rules: AlertRule[] }) {
  const { data: targets } = useNotificationTargets()
  if (rules.length === 0) return null
  return (
    <section className="shrink-0 border-b border-brand-main-800/40 px-3 py-3" aria-label="Issue alerts">
      <div className="mb-2 flex items-start justify-between gap-3">
        <div className="min-w-0">
          <h3 className="flex items-center gap-2 text-xs font-medium text-white light:text-brand-main-50">
            <Iconify.Icon icon="lucide:bug" className="size-3.5 text-white/45 light:text-black/45" />
            Issue alerts
          </h3>
          <p className="mt-0.5 text-[11px] text-white/45 light:text-black/45">
            Notify your targets when issues appear, come back or spike. Ignored and snoozed issues never notify, and each
            notification is added to the issue&apos;s timeline.
          </p>
        </div>
        <Link
          to="/observability/issues"
          className="shrink-0 text-[11px] text-white/60 hover:text-white hover:underline light:text-black/60 light:hover:text-black"
        >
          Open issues
        </Link>
      </div>
      <div className="divide-y divide-brand-main-800/50 rounded border border-brand-main-700 bg-brand-main-900/40">
        {rules.map((rule) => (
          <IssueRuleRow key={rule.id} rule={rule} targets={targets ?? []} />
        ))}
      </div>
    </section>
  )
}

function IssueRuleRow({ rule, targets }: { rule: AlertRule; targets: NonNullable<ReturnType<typeof useNotificationTargets>['data']> }) {
  const update = useUpdateAlertRule()
  const save = (patch: { enabled?: boolean; targetIds?: string[]; threshold?: number; durationSeconds?: number }, done: string) => {
    update.mutate(
      { id: rule.id, ...patch },
      {
        onSuccess: () => toast.success(done),
        onError: () => toast.error(`Could not update ${rule.name.toLowerCase()} alerts`),
      },
    )
  }
  const spike = rule.metric === 'issue.spike'
  const noTargets = (rule.targetIds ?? []).length === 0

  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-3 py-2.5">
      <div className="min-w-[220px] flex-1">
        <div className="text-xs font-medium text-white/85 light:text-black/85">{rule.name}</div>
        <div className="text-[11px] text-white/45 light:text-black/45">{issueRuleSummary(rule.metric)}</div>
        {rule.enabled && noTargets && (
          <div className="mt-0.5 text-[11px] text-warning">No targets yet, so nothing is sent.</div>
        )}
      </div>

      {spike && (
        <SpikeControls
          threshold={rule.threshold || DEFAULT_SPIKE_THRESHOLD}
          windowSeconds={rule.durationSeconds || DEFAULT_SPIKE_WINDOW}
          disabled={update.isPending}
          onThreshold={(threshold) => save({ threshold }, `Spike threshold set to ${threshold} events`)}
          onWindow={(durationSeconds) => save({ durationSeconds }, 'Spike window updated')}
        />
      )}

      <div className="w-[220px] shrink-0">
        {targets.length > 0 ? (
          <TargetMultiSelect
            targets={targets}
            selected={rule.targetIds ?? []}
            onChange={(ids) => {
              if (ids.length === 0) {
                toast.info('A rule keeps at least one target. Turn the rule off to stop notifications.')
                return
              }
              save({ targetIds: ids }, 'Targets updated')
            }}
          />
        ) : (
          <Link
            to="/observability/alerts"
            search={{ tab: 'targets' }}
            className="text-[11px] text-white/60 hover:text-white hover:underline light:text-black/60 light:hover:text-black"
          >
            Add a target first
          </Link>
        )}
      </div>

      <div className="flex w-[72px] shrink-0 items-center justify-end gap-2">
        <span className={rule.enabled ? 'text-[11px] text-success' : 'text-[11px] text-white/35 light:text-black/35'}>
          {rule.enabled ? 'On' : 'Off'}
        </span>
        <Switch
          checked={rule.enabled}
          disabled={update.isPending}
          // A fixed label: rule names can be renamed and session replay
          // records attributes.
          aria-label={SWITCH_LABELS[rule.metric] ?? 'Issue alerts'}
          onCheckedChange={(enabled) => save({ enabled }, `${rule.name} alerts ${enabled ? 'on' : 'off'}`)}
        />
      </div>
    </div>
  )
}

function SpikeControls({
  threshold,
  windowSeconds,
  disabled,
  onThreshold,
  onWindow,
}: {
  threshold: number
  windowSeconds: number
  disabled: boolean
  onThreshold: (n: number) => void
  onWindow: (seconds: number) => void
}) {
  const [draft, setDraft] = useState(String(threshold))
  useEffect(() => setDraft(String(threshold)), [threshold])
  const parsed = parseSpikeThreshold(draft)
  const commit = () => {
    if (parsed === null) {
      setDraft(String(threshold))
      return
    }
    if (parsed !== threshold) onThreshold(parsed)
  }
  const windows = SPIKE_WINDOWS.some((w) => w.value === windowSeconds)
    ? SPIKE_WINDOWS
    : [...SPIKE_WINDOWS, { value: windowSeconds, label: `${Math.round(windowSeconds / 60)} minutes` }]

  return (
    <div className="flex shrink-0 items-center gap-1.5 text-[11px] text-white/55 light:text-black/55">
      <span>At least</span>
      <Input
        value={draft}
        inputMode="numeric"
        aria-label="Spike threshold in events"
        aria-invalid={parsed === null}
        disabled={disabled}
        onChange={(e) => setDraft(e.target.value)}
        onBlur={commit}
        onKeyDown={(e) => {
          if (e.key === 'Enter') commit()
        }}
        className="h-7 w-14 border-brand-main-600 bg-brand-main-900/60 px-2 text-center text-xs text-white light:text-brand-main-50"
      />
      <span>events in</span>
      <Select value={String(windowSeconds)} onValueChange={(v) => onWindow(Number(v))} disabled={disabled}>
        <SelectTrigger
          aria-label="Spike window"
          className="h-7 w-[112px] border-brand-main-600 bg-brand-main-900/60 text-xs text-zinc-200 light:text-zinc-800"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent className="border-brand-main-600 bg-brand-main-900 text-zinc-200 light:text-zinc-800">
          {windows.map((w) => (
            <SelectItem key={w.value} value={String(w.value)}>
              {w.label}
            </SelectItem>
          ))}
        </SelectContent>
      </Select>
    </div>
  )
}
