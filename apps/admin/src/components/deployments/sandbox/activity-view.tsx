import { useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Copy, MoreHorizontal, Plus } from 'lucide-react'
import {
    useDeleteCron, useDeleteWebhook, useGatewayStatus, useRunCronNow, useSandboxCrons, useSandboxWebhooks, useUpdateCron,
} from '@/hooks/deployments/use-sandbox'
import type { SandboxCron, SandboxWebhookDef } from '@/server/sandbox'
import { QUIET_ICON_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useSandboxContext } from './sandbox-context'
import { OwnerLine } from './owner-line'
import { EventsList, useActivityEvents } from './events-list'
import { describeCron } from './cron-schedule'
import { CreateCronDialog } from './create-cron-dialog'
import { CreateWebhookDialog } from './create-webhook-dialog'

const { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger, Tooltip, TooltipProvider } = ui

// Activity for one sandbox: who owns it, what runs on it by schedule or by
// call, and what happened on it, newest first.

// Name · when · runs · next/calls · last · actions. Phones keep name, when and actions.
const ROW = 'grid items-center gap-x-4 px-4 grid-cols-[minmax(0,1fr)_minmax(0,1.2fr)_auto] md:grid-cols-[150px_minmax(0,1.3fr)_minmax(0,1.2fr)_110px_minmax(0,1fr)_auto]'
const WIDE = 'hidden md:block'
const TEXT_LINK = 'text-[13px] text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50 disabled:opacity-50'

export function ActivityView() {
    const { activeSandboxId, activeSessionId, instances } = useSandboxContext()
    const instance = instances.find((item) => item.id === activeSandboxId)
    const crons = useSandboxCrons(activeSessionId)
    const webhooks = useSandboxWebhooks(activeSessionId)
    const activity = useActivityEvents(activeSandboxId)
    const [newCron, setNewCron] = useState(false)
    const [newWebhook, setNewWebhook] = useState(false)

    const cronList = crons.data?.crons ?? []
    const webhookList = webhooks.data?.webhooks ?? []
    const nothingScheduled = !crons.isLoading && !webhooks.isLoading && cronList.length === 0 && webhookList.length === 0
    const nextCron = cronList
        .filter((c) => c.enabled && c.nextRunAt)
        .sort((a, b) => Date.parse(a.nextRunAt!) - Date.parse(b.nextRunAt!))[0]

    return (
        <TooltipProvider>
            <div className="flex h-full min-h-0 flex-col">
                <div className="min-h-0 flex-1 overflow-auto">
                    {instance && <OwnerLine instance={instance} />}

                    {nothingScheduled ? (
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-[var(--es-edge)] px-4 py-3 text-[13px] text-brand-main-400">
                            <span>Nothing runs on this sandbox on a schedule or when called.</span>
                            {activeSessionId && (
                                <span className="flex gap-3">
                                    <button type="button" className={TEXT_LINK} onClick={() => setNewCron(true)}>New cron job</button>
                                    <button type="button" className={TEXT_LINK} onClick={() => setNewWebhook(true)}>New webhook</button>
                                </span>
                            )}
                        </div>
                    ) : (
                        <>
                            {cronList.length > 0 && (
                                <Section
                                    title="On a schedule"
                                    columns={['When', 'Runs', 'Next', 'Last']}
                                    addLabel="New cron job"
                                    onAdd={() => setNewCron(true)}
                                >
                                    {cronList.map((cron) => <CronRow key={cron.id} cron={cron} />)}
                                </Section>
                            )}
                            {webhookList.length > 0 && (
                                <Section
                                    title="When called"
                                    columns={['Address', 'Runs', 'Calls', 'Last']}
                                    addLabel="New webhook"
                                    onAdd={() => setNewWebhook(true)}
                                >
                                    {webhookList.map((webhook) => <WebhookRow key={webhook.id} webhook={webhook} />)}
                                </Section>
                            )}
                            {(cronList.length === 0) !== (webhookList.length === 0) && activeSessionId && (
                                <div className="border-b border-[var(--es-edge)] px-4 py-2.5">
                                    <button
                                        type="button"
                                        className={TEXT_LINK}
                                        onClick={() => (cronList.length === 0 ? setNewCron(true) : setNewWebhook(true))}
                                    >
                                        {cronList.length === 0 ? 'New cron job' : 'New webhook'}
                                    </button>
                                </div>
                            )}
                        </>
                    )}

                    <div className="h-4" />
                    <EventsList events={activity.events} isLoading={activity.isLoading} error={activity.error} />
                </div>

                <div className="flex h-9 shrink-0 items-center gap-2 overflow-hidden whitespace-nowrap border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-400">
                    <Count n={cronList.length} one="cron" many="crons" />
                    <Sep />
                    <Count n={webhookList.length} one="webhook" many="webhooks" />
                    {nextCron && (
                        <span className="hidden sm:inline">
                            <Sep /> next run <b className="font-medium text-brand-main-100">{nextCron.name}</b> {relative(nextCron.nextRunAt!)}
                        </span>
                    )}
                    <span className="flex-1" />
                    {activity.isLive && <span className="size-1.5 rounded-full bg-success-solid" aria-label="Live" />}
                    <Count n={activity.total} one="event" many="events" />
                    <span className="hidden sm:inline">since it was created</span>
                </div>
            </div>

            {activeSessionId && (
                <>
                    <CreateCronDialog sessionId={activeSessionId} open={newCron} onOpenChange={setNewCron} />
                    <CreateWebhookDialog sessionId={activeSessionId} open={newWebhook} onOpenChange={setNewWebhook} />
                </>
            )}
        </TooltipProvider>
    )
}

// ─── Sections ───────────────────────────────────────────────────────

function Section({ title, columns, addLabel, onAdd, children }: {
    title: string
    columns: [string, string, string, string]
    addLabel: string
    onAdd: () => void
    children: ReactNode
}) {
    return (
        <section aria-label={title} className="pt-3">
            <div className={`${ROW} h-8 text-xs text-brand-main-400`}>
                <h2 className="font-medium text-brand-main-200">{title}</h2>
                <span>{columns[0]}</span>
                <span className={WIDE}>{columns[1]}</span>
                <span className={WIDE}>{columns[2]}</span>
                <span className={WIDE}>{columns[3]}</span>
                <span className="flex justify-end">
                    <Tooltip content={addLabel}>
                        <button type="button" aria-label={addLabel} onClick={onAdd} className={QUIET_ICON_BUTTON}>
                            <Plus className="size-3.5" />
                        </button>
                    </Tooltip>
                </span>
            </div>
            <ul className="border-t border-[var(--es-edge)]">{children}</ul>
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
    const url = useWebhookUrl(webhook.path)
    const failedCalls = webhook.errorCount
    const calls = `${webhook.triggerCount}, ${failedCalls === 0 ? 'none failed' : `${failedCalls} failed`}`

    const copy = () => {
        navigator.clipboard.writeText(url).then(
            () => toast.success('Webhook address copied'),
            () => toast.error('Couldn’t copy the address'),
        )
    }

    return (
        <li className={`${ROW} min-h-11 border-b border-[var(--es-edge)] py-2 ${webhook.enabled ? '' : 'opacity-60'}`}>
            <span className="truncate font-mono text-[13px] font-semibold text-brand-main-50">{webhook.name}</span>
            <span className="min-w-0 truncate font-mono text-xs text-brand-main-200" title={url}>{url.replace(/^https?:\/\//, '')}</span>
            <span className={`${WIDE} truncate font-mono text-xs text-brand-main-300`} title={webhook.command}>{webhook.command}</span>
            <span className={`${WIDE} text-[13px] ${failedCalls > 0 ? 'text-danger' : 'text-brand-main-100'}`}>{calls}</span>
            <span className={`${WIDE} truncate text-[13px] ${webhook.lastError ? 'text-danger' : 'text-brand-main-100'}`} title={webhook.lastError || undefined}>
                {webhook.lastTriggeredAt
                    ? `${at(webhook.lastTriggeredAt)}, ${webhook.lastError ? webhook.lastError : 'ok'}`
                    : 'Not called yet'}
            </span>
            <span className="flex items-center justify-end gap-1">
                <Tooltip content="Copy address">
                    <button type="button" aria-label={`Copy address of ${webhook.name}`} onClick={copy} className={QUIET_ICON_BUTTON}>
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

// Webhooks are served by the sandbox gateway on its base domain at /wh/<path>.
function useWebhookUrl(path: string): string {
    const { data: gateway } = useGatewayStatus()
    if (gateway?.baseDomain) return `${gateway.tlsEnabled ? 'https' : 'http'}://${gateway.baseDomain}/wh/${path}`
    return `${window.location.origin}/wh/${path}`
}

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

// "in 12 min", "in 15 h", "in 3 d"; past times read "5 min ago".
export function relative(ts: string, now = Date.now()): string {
    const diff = Date.parse(ts) - now
    if (Number.isNaN(diff)) return '—'
    const abs = Math.abs(diff)
    const unit = abs < 60_000 ? 'less than a minute'
        : abs < 3_600_000 ? `${Math.round(abs / 60_000)} min`
            : abs < 86_400_000 ? `${Math.round(abs / 3_600_000)} h`
                : `${Math.round(abs / 86_400_000)} d`
    if (unit === 'less than a minute') return diff >= 0 ? 'in under a minute' : 'just now'
    return diff >= 0 ? `in ${unit}` : `${unit} ago`
}

// "today 02:00", "yesterday 14:10", "Dec 3, 02:00".
export function at(ts: string, now = new Date()): string {
    const d = new Date(ts)
    if (Number.isNaN(d.getTime())) return '—'
    const time = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit', hour12: false })
    const yesterday = new Date(now)
    yesterday.setDate(now.getDate() - 1)
    if (d.toDateString() === now.toDateString()) return `today ${time}`
    if (d.toDateString() === yesterday.toDateString()) return `yesterday ${time}`
    return `${d.toLocaleDateString([], { month: 'short', day: 'numeric' })}, ${time}`
}
