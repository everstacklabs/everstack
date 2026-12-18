import { useEffect, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { cn } from '@everstack/utils/functions/cn'
import { showAlertPlanError } from '@/lib/alert-plan-error'
import { useAlertRules, useBuiltinRuleTemplates, useSeedBuiltinRules } from '@/hooks/observability/use-alerts'
import { AlertSeverity, ComparisonOperator, type BuiltinRuleTemplate } from '@/server/alerts'
import { describeMetric } from './alert-metrics'

const { Checkbox, Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } = ui

const OPERATOR_WORDS: Record<number, string> = {
    [ComparisonOperator.GT]: 'is above',
    [ComparisonOperator.LT]: 'is below',
    [ComparisonOperator.GTE]: 'is at or above',
    [ComparisonOperator.LTE]: 'is at or below',
}

const SEVERITY: Record<number, { label: string; tone: string }> = {
    [AlertSeverity.CRITICAL]: { label: 'Critical', tone: 'text-danger' },
    [AlertSeverity.WARNING]: { label: 'Warning', tone: 'text-warning' },
    [AlertSeverity.INFO]: { label: 'Info', tone: 'text-info' },
}

/** Built-ins grouped by what they read, in this order. */
const GROUPS = [
    { key: 'traffic', title: 'Traffic', match: (m: string) => !m.startsWith('score.') && !m.startsWith('eval.') },
    { key: 'outcomes', title: 'Agent outcomes', match: (m: string) => m.startsWith('score.') },
    { key: 'evals', title: 'Evals', match: (m: string) => m.startsWith('eval.') },
] as const

function minutes(seconds: number): string {
    if (seconds % 3600 === 0) return `${seconds / 3600} hour${seconds === 3600 ? '' : 's'}`
    return `${Math.round(seconds / 60)} min`
}

/** "Error rate is above 0.05 over 5 min"; eval rules fire on a regression instead. */
function condition(t: BuiltinRuleTemplate): string {
    if (t.metric === 'eval.regression') return 'A finished eval run scores below its baseline'
    const { label } = describeMetric(t.metric)
    const text = `${label.charAt(0).toUpperCase()}${label.slice(1)} ${OPERATOR_WORDS[t.operator] ?? 'is above'} ${t.threshold}`
    return t.durationSeconds > 0 ? `${text} over ${minutes(t.durationSeconds)}` : text
}

/**
 * Pick which built-in rules to add. Rules the tenant already has show as
 * added and cannot be picked again; nothing starts picked.
 */
export function BuiltinRulesDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
    const templates = useBuiltinRuleTemplates(open)
    const { data: rules } = useAlertRules()
    const seed = useSeedBuiltinRules()
    const [picked, setPicked] = useState<Set<string>>(new Set())

    useEffect(() => {
        if (open) setPicked(new Set())
    }, [open])

    const added = useMemo(() => new Set((rules ?? []).map(r => r.builtinKey).filter((k): k is string => !!k)), [rules])
    const groups = useMemo(
        () =>
            GROUPS.map(g => ({ ...g, rules: (templates.data ?? []).filter(t => g.match(t.metric)) })).filter(g => g.rules.length > 0),
        [templates.data],
    )
    const available = (templates.data ?? []).filter(t => !added.has(t.key))

    const toggle = (key: string) =>
        setPicked(prev => {
            const next = new Set(prev)
            if (next.has(key)) next.delete(key)
            else next.add(key)
            return next
        })
    const allPicked = available.length > 0 && available.every(t => picked.has(t.key))

    const submit = () => {
        const keys = [...picked]
        seed.mutate(keys, {
            onSuccess: ({ seededCount }) => {
                toast.success(seededCount === 1 ? 'Added 1 rule' : `Added ${seededCount} rules`)
                onOpenChange(false)
            },
            onError: error => {
                if (showAlertPlanError(error, 'rule')) return
                toast.error('Could not add the rules')
            },
        })
    }

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent
                aria-describedby={undefined}
                className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0! overflow-hidden p-0! sm:max-w-[480px] [&>[data-slot=dialog-close]]:top-2! [&>[data-slot=dialog-close]]:right-3!"
            >
                <DialogHeader className="m-0! shrink-0 py-2.5! pr-12! pl-4!">
                    <DialogTitle>Add built-in rules</DialogTitle>
                </DialogHeader>

                <div className="scrollbar-macos min-h-0 overflow-y-auto overscroll-contain">
                    {templates.isLoading ? (
                        <p className="px-4 py-5 text-center text-sm text-brand-main-400">Loading built-in rules…</p>
                    ) : templates.error ? (
                        <p className="px-4 py-5 text-center text-sm text-brand-main-400">Couldn't load the built-in rules.</p>
                    ) : (
                        groups.map(group => (
                            <section key={group.key}>
                                <h3 className="sticky top-0 z-[1] es-rule-b bg-[var(--es-raised-bg)] px-4 py-1 text-xs font-medium text-brand-main-300">{group.title}</h3>
                                <ul>
                                    {group.rules.map(t => {
                                        const has = added.has(t.key)
                                        const sev = SEVERITY[t.severity]
                                        return (
                                            <li key={t.key}>
                                                <label
                                                    className={cn(
                                                        'flex items-center gap-2.5 px-4 py-1',
                                                        picked.has(t.key) && !has && 'bg-[var(--es-hover)]',
                                                        has ? 'cursor-default' : 'cursor-pointer hover:bg-[var(--es-hover)]',
                                                    )}
                                                >
                                                    <Checkbox
                                                        className="shrink-0"
                                                        checked={has || picked.has(t.key)}
                                                        disabled={has || seed.isPending}
                                                        onCheckedChange={() => toggle(t.key)}
                                                        aria-label={t.name}
                                                    />
                                                    <span className="min-w-0 flex-1">
                                                        <span className={cn('block text-sm leading-5 font-medium', has ? 'text-brand-main-300' : 'text-brand-main-50')}>
                                                            {t.name}
                                                        </span>
                                                        <span className="block text-xs leading-4 text-brand-main-300 [overflow-wrap:anywhere]">{condition(t)}</span>
                                                    </span>
                                                    <span className="flex shrink-0 flex-col items-end text-xs leading-4">
                                                        {sev && <span className={sev.tone}>{sev.label}</span>}
                                                        {has && <span className="text-brand-main-400">Added</span>}
                                                    </span>
                                                </label>
                                            </li>
                                        )
                                    })}
                                </ul>
                            </section>
                        ))
                    )}
                </div>

                <DialogFooter className="mt-0! shrink-0 flex-row items-center justify-end border-t border-[var(--es-edge)] px-4 py-2">
                    {available.length > 0 && (
                        <button
                            type="button"
                            disabled={seed.isPending}
                            className="mr-auto py-1 text-xs font-medium text-brand-main-300 underline-offset-2 hover:text-brand-main-50 hover:underline"
                            onClick={() => setPicked(allPicked ? new Set() : new Set(available.map(t => t.key)))}
                        >
                            {allPicked ? 'Clear selection' : 'Select all'}
                        </button>
                    )}
                    {templates.data && available.length === 0 && (
                        <span className="mr-auto text-xs text-brand-main-400">All rules added</span>
                    )}
                    <Button variant="outline" size="sm" onClick={() => onOpenChange(false)} disabled={seed.isPending}>
                        Cancel
                    </Button>
                    <Button size="sm" onClick={submit} disabled={picked.size === 0 || seed.isPending}>
                        {seed.isPending
                            ? 'Adding…'
                            : picked.size === 0
                              ? 'Add rules'
                              : `Add ${picked.size} ${picked.size === 1 ? 'rule' : 'rules'}`}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    )
}
