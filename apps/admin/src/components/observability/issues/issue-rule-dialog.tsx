import { useEffect, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useNotificationTargets, useUpdateAlertRule } from '@/hooks/observability/use-alerts'
import { NotificationTargetType, type AlertRule } from '@/server/alerts'
import { NotificationTargetSheet } from '@/components/observability/alerts/destination-sheet'
import { TargetMultiSelect } from '@/components/layout/topbar/routes/observability/alerts'
import {
  DEFAULT_SPIKE_THRESHOLD,
  DEFAULT_SPIKE_WINDOW,
  SPIKE_WINDOWS,
  issueRuleSummary,
  parseSpikeThreshold,
} from './issue-alerts'

const {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
  Popover,
  PopoverAnchor,
  PopoverContent,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Input,
} = ui

type RulePatch = { targetIds?: string[]; threshold?: number; durationSeconds?: number }

function useSaveRule(rule: AlertRule | null) {
  const update = useUpdateAlertRule()
  const save = (patch: RulePatch, done: string) => {
    if (!rule) return
    update.mutate(
      { id: rule.id, ...patch },
      {
        onSuccess: () => toast.success(done),
        onError: () => toast.error('Could not update the rule'),
      },
    )
  }
  return { save, pending: update.isPending }
}

/**
 * Where a built-in issue rule (new, regressed, spike) notifies. Its metric
 * is fixed, so the full rule sheet does not apply. Changes save as made.
 */
export function IssueTargetsDialog({
  rule,
  onOpenChange,
}: {
  rule: AlertRule | null
  onOpenChange: (open: boolean) => void
}) {
  const { data: targets } = useNotificationTargets()
  const [creating, setCreating] = useState(false)
  const [allowPaging, setAllowPaging] = useState(false)
  const pagers = targets?.filter(t => t.targetType === NotificationTargetType.PAGERDUTY) ?? []
  const linkedPager = pagers.some(target => rule?.targetIds.includes(target.id))
  const paging = allowPaging || linkedPager
  const offered = targets?.filter(t => paging || t.targetType !== NotificationTargetType.PAGERDUTY)
  useEffect(() => { setAllowPaging(false); setCreating(false) }, [rule?.id])
  const { save, pending } = useSaveRule(rule)
  return (
    <Dialog open={rule !== null} onOpenChange={onOpenChange}>
      {rule && (
        <DialogContent className="w-[440px]">
          <DialogTitle>{rule.name}</DialogTitle>
          <DialogDescription className="text-brand-main-200">{issueRuleSummary(rule.metric)}</DialogDescription>
          <Field label="Notify">
            <label className="flex items-center gap-2 text-xs">
              <input type="checkbox" checked={paging} disabled={pending} onChange={e => {
                if (!e.target.checked && linkedPager) {
                  const remaining = rule.targetIds.filter(id => !pagers.some(p => p.id === id))
                  if (!remaining.length) { toast.info('Choose another destination or turn the rule off.'); return }
                  save({ targetIds: remaining }, 'Paging disabled')
                }
                setAllowPaging(e.target.checked)
              }} />
              Page on issue alerts
            </label>
            {offered && offered.length > 0 ? (
              <TargetMultiSelect
                targets={offered}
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
              <p className="text-xs text-brand-main-300">Choose a destination for this rule.</p>
            )}
            <ui.Button type="button" size="sm" variant="outline" disabled={pending} onClick={() => setCreating(true)}>New destination</ui.Button>
          </Field>
          <NotificationTargetSheet allowIncidents={paging} open={creating} onOpenChange={setCreating} mode="create"
            onCreated={target => save({ targetIds: [...new Set([...rule.targetIds, target.id])] }, 'Destination attached')} />
        </DialogContent>
      )}
    </Dialog>
  )
}

/**
 * The spiking rule's threshold and window, in a popover anchored to the
 * row's trailing controls (`children`).
 */
export function SpikeThresholdPopover({
  rule,
  open,
  onOpenChange,
  children,
}: {
  rule: AlertRule
  open: boolean
  onOpenChange: (open: boolean) => void
  children: ReactNode
}) {
  const { save, pending } = useSaveRule(rule)
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverAnchor asChild>{children}</PopoverAnchor>
      <PopoverContent align="end" sideOffset={6} className="w-auto p-3">
        <Field label="Alert when an issue reaches">
          <SpikeControls
            threshold={rule.threshold || DEFAULT_SPIKE_THRESHOLD}
            windowSeconds={rule.durationSeconds || DEFAULT_SPIKE_WINDOW}
            disabled={pending}
            onThreshold={(threshold) => save({ threshold }, `Spike threshold set to ${threshold} events`)}
            onWindow={(durationSeconds) => save({ durationSeconds }, 'Spike window updated')}
          />
        </Field>
      </PopoverContent>
    </Popover>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="mt-1 flex flex-col gap-1.5">
      <span className="text-[11px] font-medium text-brand-main-300">{label}</span>
      {children}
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
    <div className="flex items-center gap-1.5 text-xs text-brand-main-200">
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
      <span>and 3× the window before</span>
    </div>
  )
}
