import { Bot as BotIcon } from 'lucide-react'
import { forwardRef, useImperativeHandle, useState } from 'react'
import { ui } from '@everstack/ui'
import { ROW_DIVIDER, SkelRows } from '@everstack/ui/rows'
import { cn } from '@everstack/utils/functions/cn'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import {
    describeBotError,
    isSessionError,
    useBots,
    useDeleteBot,
    useRotateBotKey,
    useUpdateBot,
    type Bot,
    type UpdateBotInput,
} from '@/hooks/gateway/use-bots'
import { useRemoteAgents } from '@/hooks/gateway/use-interop'
import { SURFACE_INFO, SURFACES, kindEntry, kindName, type Surface } from './bot-catalog'
import { BotLogo } from './bot-logo'
import { BotSetup, inputClass } from './bot-setup'
import { BotSheet, BotSheetActions } from './bot-sheet'
import { ConnectBotSheet } from './connect-bot-sheet'
import { KeyReveal, useGuardedClose } from './key-reveal'
import { RateLimitField, RemoteSelect, SurfaceChecklist, parseRateLimitInput } from './bot-fields'

const {
    AlertDialog,
    AlertDialogCancel,
    AlertDialogContent,
    AlertDialogDescription,
    AlertDialogFooter,
    AlertDialogHeader,
    AlertDialogTitle,
    Button,
    Input,
    Label,
} = ui

const UNITS: [Intl.RelativeTimeFormatUnit, number][] = [
    ['year', 365 * 24 * 3600],
    ['month', 30 * 24 * 3600],
    ['week', 7 * 24 * 3600],
    ['day', 24 * 3600],
    ['hour', 3600],
    ['minute', 60],
]

// The gateway masks a key as its first and last characters around a long run
// of asterisks. A row only needs enough to tell two keys apart.
export function shortKeyHint(hint: string): string {
    if (hint.length <= 14) return hint
    return `${hint.slice(0, 3)}...${hint.slice(-4)}`
}

export function relativeTime(iso: string, now = Date.now()): string {
    const seconds = Math.round((new Date(iso).getTime() - now) / 1000)
    if (Number.isNaN(seconds)) return ''
    const format = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })
    for (const [unit, size] of UNITS) {
        if (Math.abs(seconds) >= size) return format.format(Math.trunc(seconds / size), unit)
    }
    return 'just now'
}

const count = (n: number) => n.toLocaleString('en-US')

/** One quiet line of 30-day usage. Hidden for a bot that never called. The
 *  per-surface split is in the title. */
export function UsageLine({ bot }: { bot: Bot }) {
    const calls = bot.usage?.calls_30d ?? 0
    if (calls === 0 && !bot.last_seen_at) return null
    const bySurface = bot.usage?.by_surface ?? {}
    const breakdown = SURFACES.filter((s) => (bySurface[s] ?? 0) > 0)
        .map((s) => `${SURFACE_INFO[s].label} ${count(bySurface[s] ?? 0)}`)
        .join(', ')
    return (
        <span title={calls > 0 && breakdown ? breakdown : undefined}>
            {count(calls)} {calls === 1 ? 'call' : 'calls'} in 30 days
            {calls > 0 && breakdown && <span className="sr-only"> ({breakdown})</span>}
        </span>
    )
}

function SurfaceChips({ surfaces }: { surfaces: string[] }) {
    return (
        <span className="flex flex-wrap gap-1">
            {SURFACES.filter((s) => surfaces.includes(s)).map((s: Surface) => (
                <span
                    key={s}
                    className="rounded border border-[var(--es-edge)] bg-[var(--es-hover)] px-1.5 py-px text-[10px] text-brand-main-300"
                >
                    {SURFACE_INFO[s].label}
                </span>
            ))}
        </span>
    )
}

function ConfirmDialog({
    open,
    title,
    description,
    confirmLabel,
    pending,
    error,
    onConfirm,
    onCancel,
}: {
    open: boolean
    title: string
    description: string
    confirmLabel: string
    pending: boolean
    error: unknown
    onConfirm: () => void
    onCancel: () => void
}) {
    return (
        <AlertDialog open={open} onOpenChange={(value) => !value && !pending && onCancel()}>
            <AlertDialogContent className="sm:max-w-md">
                <AlertDialogHeader>
                    <AlertDialogTitle>{title}</AlertDialogTitle>
                    <AlertDialogDescription>{description}</AlertDialogDescription>
                </AlertDialogHeader>
                {error ? (
                    <p role="alert" className="text-sm text-danger">
                        {describeBotError(error)}
                    </p>
                ) : null}
                <AlertDialogFooter>
                    <AlertDialogCancel disabled={pending}>Cancel</AlertDialogCancel>
                    <Button variant="destructive" disabled={pending} onClick={onConfirm}>
                        {pending ? 'Working…' : confirmLabel}
                    </Button>
                </AlertDialogFooter>
            </AlertDialogContent>
        </AlertDialog>
    )
}

// Mounted fresh for each open, so it starts from that bot's values.
function EditBotSheet({ bot, onClose }: { bot: Bot | null; onClose: () => void }) {
    const update = useUpdateBot()
    const remotes = useRemoteAgents()
    const [name, setName] = useState(bot?.name ?? '')
    const [surfaces, setSurfaces] = useState<string[]>(bot?.surfaces ?? [])
    const [remote, setRemote] = useState(bot?.remote_agent ?? '')
    const [rateLimit, setRateLimit] = useState(bot?.rate_limit_rpm != null ? String(bot.rate_limit_rpm) : '')
    const limit = parseRateLimitInput(rateLimit)

    const remoteList = remotes.data ?? []
    const showRemote = Boolean(kindEntry(bot?.kind ?? '')?.exposesA2a) && (remoteList.length > 0 || Boolean(bot?.remote_agent))
    const save = () => {
        if (!bot || !limit.ok) return
        const body: UpdateBotInput = { id: bot.id }
        if (name.trim() !== bot.name) body.name = name.trim()
        const sameSurfaces =
            surfaces.length === bot.surfaces.length && surfaces.every((s) => bot.surfaces.includes(s))
        if (!sameSurfaces) body.surfaces = surfaces
        if ((remote || null) !== bot.remote_agent) body.remote_agent = remote || null
        if (limit.value !== (bot.rate_limit_rpm ?? null)) body.rate_limit_rpm = limit.value
        if (Object.keys(body).length === 1) {
            onClose()
            return
        }
        update.mutate(body, { onSuccess: onClose })
    }

    const formId = 'edit-bot-form'

    return (
        <BotSheet
            open={bot !== null}
            // Closing mid-save would hide whether the change went through.
            onOpenChange={(value) => !value && !update.isPending && onClose()}
            kind={bot?.kind}
            title="Edit bot"
            description={bot ? `${kindName(bot.kind)}. The key stays the same.` : ''}
            footer={
                <BotSheetActions error={update.isError ? `Could not save. ${describeBotError(update.error)}` : undefined}>
                    <Button type="button" variant="outline" onClick={onClose} disabled={update.isPending}>
                        Cancel
                    </Button>
                    <Button
                        type="submit"
                        form={formId}
                        disabled={update.isPending || !name.trim() || surfaces.length === 0 || !limit.ok}
                    >
                        {update.isPending ? 'Saving…' : 'Save'}
                    </Button>
                </BotSheetActions>
            }
        >
            <form
                id={formId}
                className="min-w-0 space-y-6"
                onSubmit={(event) => {
                    event.preventDefault()
                    save()
                }}
            >
                <div className="space-y-2">
                    <Label htmlFor="edit-bot-name">Name</Label>
                    <Input
                        id="edit-bot-name"
                        value={name}
                        onChange={(event) => setName(event.target.value)}
                        maxLength={64}
                        required
                        className={inputClass}
                    />
                </div>
                {bot && <SurfaceChecklist kind={bot.kind} value={surfaces} onChange={setSurfaces} idPrefix="edit" />}
                {showRemote && (
                    <RemoteSelect
                        remotes={
                            bot?.remote_agent && !remoteList.some((r) => r.name === bot.remote_agent)
                                ? [...remoteList, { id: bot.remote_agent, name: bot.remote_agent } as (typeof remoteList)[number]]
                                : remoteList
                        }
                        value={remote}
                        onChange={setRemote}
                    />
                )}
                <RateLimitField value={rateLimit} onChange={setRateLimit} idPrefix="edit" />
            </form>
        </BotSheet>
    )
}

/** Setup for an existing bot. Right after a rotation it also holds the new
 *  key; otherwise the snippets show a placeholder. */
function SetupSheet({ target, onClose }: { target: { bot: Bot; key?: string } | null; onClose: () => void }) {
    const guard = useGuardedClose(() => {
        guard.reset()
        onClose()
    })
    const hasKey = Boolean(target?.key)
    return (
        <>
            <BotSheet
                open={target !== null}
                onOpenChange={(value) => !value && guard.request(hasKey)}
                kind={target?.bot.kind}
                title={target ? (hasKey ? `New key for ${target.bot.name}` : `Set up ${target.bot.name}`) : ''}
                description={
                    target
                        ? hasKey
                            ? 'The previous key stops working within 30 seconds. Update the bot with this one.'
                            : `For ${kindName(target.bot.kind)}. Keys are shown only once, so snippets use a placeholder for it.`
                        : ''
                }
                footer={
                    <BotSheetActions>
                        <Button onClick={() => guard.request(hasKey)}>Done</Button>
                    </BotSheetActions>
                }
            >
                {target &&
                    (target.key ? (
                        <KeyReveal
                            apiKey={target.key}
                            apiKeyId={target.bot.api_key_id}
                            kind={target.bot.kind}
                            surfaces={target.bot.surfaces}
                            onCopied={guard.markCopied}
                        />
                    ) : (
                        <BotSetup kind={target.bot.kind} surfaces={target.bot.surfaces} apiKeyId={target.bot.api_key_id} />
                    ))}
            </BotSheet>
            {guard.confirm}
        </>
    )
}

/** Lets a page toolbar open Connect a bot. */
export type BotsPanelHandle = { connect: () => void }

export const BotsPanel = forwardRef<
    BotsPanelHandle,
    {
        /** Draws Connect a bot above the list; off when the page toolbar has it. */
        inlineConnect?: boolean
    }
>(function BotsPanel({ inlineConnect = true }, ref) {
    const bots = useBots()
    const remotes = useRemoteAgents()
    const rotate = useRotateBotKey()
    const del = useDeleteBot()
    const [connectOpen, setConnectOpen] = useState(false)
    const [editing, setEditing] = useState<Bot | null>(null)
    // Each Edit click mounts a fresh sheet; closing keeps that one mounted so it
    // can slide shut.
    const [editSeq, setEditSeq] = useState(0)
    const [setup, setSetup] = useState<{ bot: Bot; key?: string } | null>(null)
    const [rotating, setRotating] = useState<Bot | null>(null)
    const [removing, setRemoving] = useState<Bot | null>(null)

    const list = bots.data ?? []
    useImperativeHandle(ref, () => ({ connect: () => setConnectOpen(true) }))
    const sessionLost = bots.isError && isSessionError(bots.error)

    const confirmRotate = () => {
        if (!rotating) return
        let key = ''
        rotate.mutate(
            {
                id: rotating.id,
                onKey: (value) => {
                    key = value
                },
            },
            {
                onSuccess: (bot) => {
                    setRotating(null)
                    rotate.reset()
                    setSetup({ bot, key })
                },
            },
        )
    }

    return (
        <div>
            {list.length > 0 && (
                <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 es-rule-b">
                    <p className="max-w-xl text-xs leading-5 text-brand-main-300">
                        Each bot gets its own key that can only use the parts of this gateway you allow. The bot runs
                        wherever you run it.
                    </p>
                    {inlineConnect && <Button onClick={() => setConnectOpen(true)}>Connect a bot</Button>}
                </div>
            )}

            {bots.isLoading && (
                <SkelRows count={4} label="Loading bots" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
            )}
            {sessionLost && (
                <p role="alert" className="px-4 py-3 text-sm text-danger">
                    {describeBotError(bots.error)}{' '}
                    <a className="underline" href="/login">
                        Sign in
                    </a>
                </p>
            )}
            {bots.isError && !sessionLost && (
                <p role="alert" className="px-4 py-3 text-sm text-danger">
                    Unable to load bots. {describeBotError(bots.error)}{' '}
                    <Button variant="link" size="xs" className="h-auto px-0 text-sm text-danger underline" onClick={() => bots.refetch()}>
                        Retry
                    </Button>
                </p>
            )}

            {bots.isSuccess && list.length === 0 && (
                <ListEmpty
                    icon={BotIcon}
                    title="No bots connected"
                    action={inlineConnect ? <Button onClick={() => setConnectOpen(true)}>Connect a bot</Button> : undefined}
                >
                    A bot connection gives one personal bot, such as OpenClaw or Hermes Agent, its own key that can only
                    use the models, tools, traces or agents you choose. After you connect it, you get the exact config to
                    paste into the bot.
                </ListEmpty>
            )}

            {list.length > 0 && (
                <ul className={cn(ROW_DIVIDER, 'es-rule-b')} aria-label="Bots">
                    {list.map((bot) => (
                        <li key={bot.id} className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-x-3 gap-y-1 px-4 py-3 sm:flex sm:items-center">
                            <BotLogo kind={bot.kind} />
                            <div className="flex min-w-0 flex-1 flex-col gap-1">
                                <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                                    <span className="text-sm text-brand-main-50 wrap-anywhere sm:truncate">{bot.name}</span>
                                    <span className="text-xs text-brand-main-400">{kindName(bot.kind)}</span>
                                    <SurfaceChips surfaces={bot.surfaces} />
                                </span>
                                <span className="flex min-w-0 flex-wrap gap-x-3 text-xs text-brand-main-400 wrap-anywhere">
                                    <span>
                                        Key <code className="font-mono">{shortKeyHint(bot.key_hint)}</code>
                                    </span>
                                    <span>
                                        {bot.last_seen_at
                                            ? `Last seen ${relativeTime(bot.last_seen_at)}`
                                            : 'Not connected yet'}
                                    </span>
                                    <UsageLine bot={bot} />
                                    {bot.rate_limit_rpm != null && <span>{count(bot.rate_limit_rpm)} requests/min</span>}
                                    {bot.remote_agent && <span>Remote agent: {bot.remote_agent}</span>}
                                </span>
                            </div>
                            <div className="col-start-2 flex shrink-0 items-center justify-end gap-1">
                                <Button variant="ghost" size="sm" onClick={() => setSetup({ bot })}>
                                    Setup<span className="sr-only"> {bot.name}</span>
                                </Button>
                                <RowMenu label="Bot actions">
                                    <RowMenuItem
                                        icon="lucide:pencil"
                                        label="Edit"
                                        onSelect={() => {
                                            setEditing(bot)
                                            setEditSeq((n) => n + 1)
                                        }}
                                    />
                                    <RowMenuItem
                                        icon="lucide:key-round"
                                        label="New key"
                                        onSelect={() => {
                                            rotate.reset()
                                            setRotating(bot)
                                        }}
                                    />
                                    <RowMenuItem
                                        icon="lucide:trash-2"
                                        label="Remove"
                                        danger
                                        onSelect={() => {
                                            del.reset()
                                            setRemoving(bot)
                                        }}
                                    />
                                </RowMenu>
                            </div>
                        </li>
                    ))}
                </ul>
            )}

            <ConnectBotSheet
                open={connectOpen}
                onOpenChange={setConnectOpen}
                bots={list}
                remotes={remotes.data ?? []}
            />
            <EditBotSheet key={editSeq} bot={editing} onClose={() => setEditing(null)} />
            <SetupSheet target={setup} onClose={() => setSetup(null)} />
            <ConfirmDialog
                open={rotating !== null}
                title={`Make a new key for ${rotating?.name ?? ''}?`}
                description="The current key stops working within 30 seconds. You will see the new key once and need to update the bot with it. Its 30-day call count starts again from zero."
                confirmLabel="Make new key"
                pending={rotate.isPending}
                error={rotate.error}
                onConfirm={confirmRotate}
                onCancel={() => setRotating(null)}
            />
            <ConfirmDialog
                open={removing !== null}
                title={`Remove ${removing?.name ?? ''}?`}
                description="The bot's key is revoked and stops working within 30 seconds. The bot itself keeps running wherever you host it."
                confirmLabel="Remove"
                pending={del.isPending}
                error={del.error}
                onConfirm={() =>
                    removing && del.mutate({ id: removing.id }, { onSuccess: () => setRemoving(null) })
                }
                onCancel={() => setRemoving(null)}
            />
        </div>
    )
})
