import { useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { CalendarClock, Copy, MoreHorizontal, Plus, Webhook } from 'lucide-react'
import {
    useDeleteCron, useDeleteWebhook, useRunCronNow, useSandboxCrons, useSandboxWebhooks, useUpdateCron,
} from '@/hooks/deployments/use-sandbox'
import type { SandboxCron, SandboxWebhookDef } from '@/server/sandbox'
import { QUIET_BUTTON, QUIET_ICON_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useSandboxContext } from './sandbox-context'
import { describeCron } from './cron-schedule'
import { CreateCronDialog } from './create-cron-dialog'
import { CreateWebhookDialog } from './create-webhook-dialog'
import { at, relative } from './activity-view'

const { Button, DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, Tooltip, TooltipProvider } = ui

// Automations for one sandbox: commands it runs on a schedule (cron jobs)
// and when something calls it (webhooks). What they did shows on Activity.

// Name · when · runs · next/calls · last · actions. Phones keep name, when and actions.
const ROW = 'grid items-center gap-x-4 px-4 grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_auto] md:grid-cols-[150px_minmax(0,1.3fr)_minmax(0,1.2fr)_110px_minmax(0,1fr)_auto]'
const WIDE = 'hidden md:block'
const TEXT_LINK = 'text-[13px] text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50 disabled:opacity-50'
const ICON_TILE = 'grid shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-secondary-300 shadow-[var(--es-shadow-control)]'

const KINDS = {
    cron: {
        icon: CalendarClock,
        title: 'Cron jobs',
        lead: 'Run on a schedule',
        about: 'Runs a command in this sandbox at set times, in UTC: a nightly sync, a cleanup, a report.',
        add: 'New cron job',
        columns: ['When', 'Runs', 'Next', 'Last'] as const,
    },
    webhook: {
        icon: Webhook,
        title: 'Webhooks',
        lead: 'Run when called',
        about: 'Gives this sandbox a URL. Each POST to it runs a command: a CI step, a GitHub event, a bot.',
        add: 'New webhook',
        columns: ['Path', 'Runs', 'Calls', 'Last'] as const,
    },
}
type Kind = keyof typeof KINDS

export function AutomationsView() {
    const { activeSessionId, activeSandboxId } = useSandboxContext()
    const crons = useSandboxCrons(activeSessionId, activeSandboxId)
    const webhooks = useSandboxWebhooks(activeSessionId)
    const [creating, setCreating] = useState<Kind | null>(null)

    const cronList = crons.data?.crons ?? []
    const webhookList = webhooks.data?.webhooks ?? []
    const loading = crons.isLoading || webhooks.isLoading
    const none = !loading && !crons.error && !webhooks.error && cronList.length === 0 && webhookList.length === 0
    const nextCron = cronList
        .filter((c) => c.enabled && c.nextRunAt)
        .sort((a, b) => Date.parse(a.nextRunAt!) - Date.parse(b.nextRunAt!))[0]
    const add = activeSessionId ? (kind: Kind) => setCreating(kind) : undefined

    return (
        <TooltipProvider>
            <div className="flex h-full min-h-0 flex-col">
                <div className="min-h-0 flex-1 overflow-auto">
                    {(crons.error || webhooks.error) && (
                        <p className="border-b border-[var(--es-edge)] px-4 py-2.5 text-[13px] text-danger">
                            Couldn’t load this sandbox’s {crons.error && webhooks.error ? 'cron jobs and webhooks' : crons.error ? 'cron jobs' : 'webhooks'}. Reload to try again.
                        </p>
                    )}
                    {loading ? (
                        <p className="px-4 py-3 text-[13px] text-brand-main-400">Loading automations…</p>
                    ) : none ? (
                        <Starters onAdd={add} />
                    ) : (
                        <>
                            <Section kind="cron" count={cronList.length} onAdd={add}>
                                {cronList.map((cron) => <CronRow key={cron.id} cron={cron} />)}
                            </Section>
                            <Section kind="webhook" count={webhookList.length} onAdd={add}>
                                {webhookList.map((webhook) => <WebhookRow key={webhook.id} webhook={webhook} />)}
                            </Section>
                        </>
                    )}
                </div>

                <div className="flex h-9 shrink-0 items-center gap-2 overflow-hidden whitespace-nowrap border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-400">
                    <Count n={cronList.length} one="cron job" many="cron jobs" />
                    <Sep />
                    <Count n={webhookList.length} one="webhook" many="webhooks" />
                    {nextCron && (
                        <span className="hidden sm:inline">
                            <Sep /> next run <b className="font-medium text-brand-main-100">{nextCron.name}</b> {relative(nextCron.nextRunAt!)}
                        </span>
                    )}
                </div>
            </div>

            {activeSessionId && (
                <>
                    <CreateCronDialog sessionId={activeSessionId} open={creating === 'cron'} onOpenChange={(open) => setCreating(open ? 'cron' : null)} />
                    <CreateWebhookDialog sessionId={activeSessionId} open={creating === 'webhook'} onOpenChange={(open) => setCreating(open ? 'webhook' : null)} />
                </>
            )}
        </TooltipProvider>
    )
}

// ─── Sections ───────────────────────────────────────────────────────

/** Nothing set up yet: the two kinds side by side, each saying what it is for. */
function Starters({ onAdd }: { onAdd?: (kind: Kind) => void }) {
    return (
        <div className="grid gap-3 p-4 md:grid-cols-2">
            {(Object.keys(KINDS) as Kind[]).map((kind) => {
                const { icon: Icon, lead, title, about, add } = KINDS[kind]
                return (
                    <section key={kind} aria-label={title} className="es-raised flex flex-col gap-3 rounded-xl p-4">
                        <div className="flex items-center gap-3">
                            <span className={`${ICON_TILE} size-9`}><Icon aria-hidden className="size-[18px]" /></span>
                            <div className="min-w-0">
                                <h2 className="text-sm font-medium text-brand-main-50">{lead}</h2>
                                <p className="text-xs text-brand-main-400">{title}</p>
                            </div>
                        </div>
                        <p className="flex-1 text-[13px] leading-5 text-brand-main-300">{about}</p>
                        {onAdd && (
                            <div>
                                <Button variant="outline" size="sm" onClick={() => onAdd(kind)}>
                                    <Plus aria-hidden className="size-3.5" />
                                    {add}
                                </Button>
                            </div>
                        )}
                    </section>
                )
            })}
        </div>
    )
}

function Section({ kind, count, onAdd, children }: {
    kind: Kind
    count: number
    onAdd?: (kind: Kind) => void
    children: ReactNode
}) {
    const { icon: Icon, title, lead, about, add, columns } = KINDS[kind]
    return (
        <section aria-label={title} className="pt-4">
            <div className="flex items-center gap-3 px-4 pb-2.5">
                <span className={`${ICON_TILE} size-7`}><Icon aria-hidden className="size-4" /></span>
                <h2 className="text-sm font-medium text-brand-main-50">{title}</h2>
                <span className="text-xs text-brand-main-400">{lead.toLowerCase()}</span>
                <span className="flex-1" />
                {onAdd && (
                    <button type="button" className={QUIET_BUTTON} onClick={() => onAdd(kind)}>
                        <Plus aria-hidden />
                        {add}
                    </button>
                )}
            </div>
            {count === 0 ? (
                <p className="border-y border-[var(--es-edge)] px-4 py-3 text-[13px] text-brand-main-400">
                    None yet. {about}
                </p>
            ) : (
                <>
                    <div className={`${ROW} h-8 border-t border-[var(--es-edge)] text-xs text-brand-main-400`}>
                        <span>Name</span>
                        <span>{columns[0]}</span>
                        <span className={WIDE}>{columns[1]}</span>
                        <span className={WIDE}>{columns[2]}</span>
                        <span className={WIDE}>{columns[3]}</span>
                        <span />
                    </div>
                    <ul className="border-t border-[var(--es-edge)]">{children}</ul>
                </>
            )}
        </section>
    )
}

function CronRow({ cron }: { cron: SandboxCron }) {
    const runNow = useRunCronNow()
    const update = useUpdateCron()
    const remove = useDeleteCron()
    const human = describeCron(cron.schedule)
    const failed = !!cron.lastError

    return (
        <li className={`${ROW} min-h-11 border-b border-[var(--es-edge)] py-2 ${cron.enabled ? '' : 'opacity-60'}`}>
            <span className="truncate font-mono text-[13px] font-semibold text-brand-main-50">{cron.name}</span>
            <span className="min-w-0 truncate text-[13px] text-brand-main-100">
                {human ?? ''}
                <span className={`font-mono text-xs text-brand-main-400 ${human ? 'ml-2' : ''}`}>{cron.schedule}</span>
                {human && <span className="ml-1 text-xs text-brand-main-450">UTC</span>}
                {!cron.enabled && <span className="ml-2 text-xs text-brand-main-400">paused</span>}
            </span>
            <span className={`${WIDE} truncate font-mono text-xs text-brand-main-300`} title={cron.command}>{cron.command}</span>
            <span className={`${WIDE} text-[13px] text-brand-main-100`}>{cron.enabled && cron.nextRunAt ? relative(cron.nextRunAt) : '—'}</span>
            <span className={`${WIDE} truncate text-[13px] ${failed ? 'text-danger' : 'text-brand-main-100'}`} title={cron.lastError || undefined}>
                {cron.lastRunAt ? (failed ? `failed ${at(cron.lastRunAt)}: ${cron.lastError}` : at(cron.lastRunAt)) : 'Not run yet'}
            </span>
            <span className="flex items-center justify-end gap-1">
                <button
                    type="button"
                    className={`${TEXT_LINK} mr-1 whitespace-nowrap`}
                    disabled={runNow.isPending}
                    onClick={() => runNow.mutate(cron.id, {
                        onSuccess: () => toast.success(`Running ${cron.name}`),
                        onError: (err) => toast.error(err.message),
                    })}
                >
                    {runNow.isPending ? 'Starting…' : 'Run now'}
                </button>
                <RowMenu label={`More for ${cron.name}`}>
                    <DropdownMenuItem
                        onSelect={() => update.mutate({ cronId: cron.id, enabled: !cron.enabled }, {
                            onSuccess: () => toast.success(cron.enabled ? `${cron.name} paused` : `${cron.name} resumed`),
                            onError: (err) => toast.error(err.message),
                        })}
                    >
                        {cron.enabled ? 'Pause' : 'Resume'}
                    </DropdownMenuItem>
                    <DropdownMenuItem
                        className="text-danger"
                        onSelect={() => remove.mutate(cron.id, {
                            onSuccess: () => toast.success(`Deleted ${cron.name}`),
                            onError: (err) => toast.error(err.message),
                        })}
                    >
                        Delete
                    </DropdownMenuItem>
                </RowMenu>
            </span>
        </li>
    )
}

function WebhookRow({ webhook }: { webhook: SandboxWebhookDef }) {
    const remove = useDeleteWebhook()
    const url = `/wh/${webhook.path}`
    const failedCalls = webhook.errorCount
    const calls = `${webhook.triggerCount}, ${failedCalls === 0 ? 'none failed' : `${failedCalls} failed`}`

    const copy = () => {
        navigator.clipboard.writeText(url).then(
            () => toast.success('Webhook path copied'),
            () => toast.error('Couldn’t copy the path'),
        )
    }

    return (
        <li className={`${ROW} min-h-11 border-b border-[var(--es-edge)] py-2 ${webhook.enabled ? '' : 'opacity-60'}`}>
            <span className="truncate font-mono text-[13px] font-semibold text-brand-main-50">{webhook.name}</span>
            <span className="min-w-0 truncate font-mono text-xs text-brand-main-200" title={`POST to ${url} on your sandbox gateway`}>{url}</span>
            <span className={`${WIDE} truncate font-mono text-xs text-brand-main-300`} title={webhook.command}>{webhook.command}</span>
            <span className={`${WIDE} text-[13px] ${failedCalls > 0 ? 'text-danger' : 'text-brand-main-100'}`}>{calls}</span>
            <span className={`${WIDE} truncate text-[13px] ${webhook.lastError ? 'text-danger' : 'text-brand-main-100'}`} title={webhook.lastError || undefined}>
                {webhook.lastTriggeredAt
                    ? `${at(webhook.lastTriggeredAt)}, ${webhook.lastError ? webhook.lastError : 'ok'}`
                    : 'Not called yet'}
            </span>
            <span className="flex items-center justify-end gap-1">
                <Tooltip content="Copy path">
                    <button type="button" aria-label={`Copy path of ${webhook.name}`} onClick={copy} className={QUIET_ICON_BUTTON}>
                        <Copy className="size-3.5" />
                    </button>
                </Tooltip>
                <RowMenu label={`More for ${webhook.name}`}>
                    <DropdownMenuItem
                        className="text-danger"
                        onSelect={() => remove.mutate(webhook.id, {
                            onSuccess: () => toast.success(`Deleted ${webhook.name}`),
                            onError: (err) => toast.error(err.message),
                        })}
                    >
                        Delete
                    </DropdownMenuItem>
                </RowMenu>
            </span>
        </li>
    )
}

function RowMenu({ label, children }: { label: string; children: ReactNode }) {
    return (
        <DropdownMenu>
            <DropdownMenuTrigger asChild>
                <button type="button" aria-label={label} className={QUIET_ICON_BUTTON}>
                    <MoreHorizontal className="size-3.5" />
                </button>
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-40">{children}</DropdownMenuContent>
        </DropdownMenu>
    )
}

// ─── Helpers ────────────────────────────────────────────────────────

function Count({ n, one, many }: { n: number; one: string; many: string }) {
    return (
        <span>
            <b className="font-medium tabular-nums text-brand-main-100">{n}</b> {n === 1 ? one : many}
        </span>
    )
}

function Sep() {
    return <span aria-hidden="true">·</span>
}
