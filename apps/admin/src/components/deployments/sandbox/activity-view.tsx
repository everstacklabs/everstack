import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { useSandboxCrons, useSandboxWebhooks } from '@/hooks/deployments/use-sandbox'
import { useSandboxContext } from './sandbox-context'
import { OwnerLine } from './owner-line'
import { EventsList, useActivityEvents } from './events-list'

const { TooltipProvider } = ui

// Activity for one sandbox: who owns it and what happened on it, newest
// first. What it runs on a schedule or when called lives on Automations.

const TEXT_LINK = 'text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'

export function ActivityView() {
    const { activeSandboxId, activeSessionId, instances } = useSandboxContext()
    const instance = instances.find((item) => item.id === activeSandboxId)
    const activity = useActivityEvents(activeSandboxId)
    const crons = useSandboxCrons(activeSessionId, activeSandboxId)
    const webhooks = useSandboxWebhooks(activeSessionId)
    const automations = (crons.data?.crons?.length ?? 0) + (webhooks.data?.webhooks?.length ?? 0)

    return (
        <TooltipProvider>
            <div className="flex h-full min-h-0 flex-col">
                <div className="min-h-0 flex-1 overflow-auto">
                    {instance && <OwnerLine instance={instance} />}
                    <div className="h-4" />
                    <EventsList events={activity.events} isLoading={activity.isLoading} error={activity.error} />
                </div>

                <div className="flex h-9 shrink-0 items-center gap-2 overflow-hidden whitespace-nowrap border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-400">
                    <span>
                        <b className="font-medium tabular-nums text-brand-main-100">{activity.total}</b> {activity.total === 1 ? 'event' : 'events'}
                    </span>
                    <span className="hidden sm:inline">since it was created</span>
                    <span className="flex-1" />
                    {activeSandboxId && (
                        <Link to="/deployments/sandboxes/$sandboxId/automations" params={{ sandboxId: activeSandboxId }} className={TEXT_LINK}>
                            {automations === 0 ? 'Set up automations' : `${automations} ${automations === 1 ? 'automation' : 'automations'}`}
                        </Link>
                    )}
                </div>
            </div>
        </TooltipProvider>
    )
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
