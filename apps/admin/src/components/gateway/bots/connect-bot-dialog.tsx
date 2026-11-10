import { useEffect, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { describeBotError, useCreateBot, type Bot } from '@/hooks/gateway/use-bots'
import type { RemoteAgent } from '@/hooks/gateway/use-interop'
import { BOT_CATALOG, defaultSurfaces, kindEntry, type BotKind } from './bot-catalog'
import { BotLogo } from './bot-logo'
import { inputClass, mutedClass } from './bot-setup'
import { KeyReveal, useGuardedClose } from './key-reveal'
import { RateLimitField, RemoteSelect, SurfaceChecklist, parseRateLimitInput } from './bot-fields'

const { Badge, Button, Dialog, DialogContent, DialogDescription, DialogTitle, Input, Label } = ui

function suggestName(kind: string, bots: Bot[]): string {
    const taken = new Set(bots.map((b) => b.name))
    for (let n = 1; ; n += 1) {
        const name = `${kind}-${n}`
        if (!taken.has(name)) return name
    }
}

export function ConnectBotDialog({
    open,
    onOpenChange,
    bots,
    remotes,
}: {
    open: boolean
    onOpenChange: (open: boolean) => void
    bots: Bot[]
    remotes: RemoteAgent[]
}) {
    const create = useCreateBot()
    const [kind, setKind] = useState<BotKind>('openclaw')
    const [name, setName] = useState('')
    const [nameEdited, setNameEdited] = useState(false)
    const [surfaces, setSurfaces] = useState<string[]>(defaultSurfaces('openclaw'))
    const [remote, setRemote] = useState('')
    const [rateLimit, setRateLimit] = useState('')
    // The key lives only here, for as long as this window is open.
    const [created, setCreated] = useState<{ bot: Bot; key: string } | null>(null)
    // Step 2 starts at the top, where the key is, even if step 1 was scrolled.
    const topRef = useRef<HTMLHeadingElement>(null)
    useEffect(() => {
        const dialog = topRef.current?.closest('[role="dialog"]')
        if (created && dialog) dialog.scrollTop = 0
    }, [created])

    const close = () => {
        setCreated(null)
        create.reset()
        guard.reset()
        onOpenChange(false)
    }
    const guard = useGuardedClose(close)

    const chooseKind = (next: BotKind) => {
        setKind(next)
        setSurfaces(defaultSurfaces(next))
        if (!kindEntry(next)?.exposesA2a) setRemote('')
        if (!nameEdited) setName(suggestName(next, bots))
    }

    // Reset the form each time the window opens.
    const [wasOpen, setWasOpen] = useState(false)
    if (open !== wasOpen) {
        setWasOpen(open)
        if (open) {
            setKind('openclaw')
            setSurfaces(defaultSurfaces('openclaw'))
            setName(suggestName('openclaw', bots))
            setNameEdited(false)
            setRemote('')
            setRateLimit('')
            setCreated(null)
        }
    }

    const limit = parseRateLimitInput(rateLimit)
    const submit = () => {
        if (!name.trim() || surfaces.length === 0 || !limit.ok) return
        let key = ''
        create.mutate(
            {
                name: name.trim(),
                kind,
                surfaces,
                ...(remote ? { remote_agent: remote } : {}),
                ...(limit.value !== null ? { rate_limit_rpm: limit.value } : {}),
                onKey: (value) => {
                    key = value
                },
            },
            { onSuccess: (bot) => setCreated({ bot, key }) },
        )
    }

    const entry = kindEntry(kind)
    const showRemote = Boolean(entry?.exposesA2a) && remotes.length > 0

    return (
        <>
            <Dialog
                open={open}
                onOpenChange={(value) => {
                    if (value) onOpenChange(true)
                    // Closing mid-request would drop the key the gateway is about to return.
                    else if (!create.isPending) guard.request(Boolean(created))
                }}
            >
                <DialogContent className="max-h-[90dvh] overflow-y-auto overflow-x-hidden sm:max-w-[760px]">
                    {!created ? (
                        <>
                            <DialogTitle>Connect a bot</DialogTitle>
                            <DialogDescription className="text-brand-main-300">
                                The bot gets its own key that can only use what you allow here.
                            </DialogDescription>
                            <form
                                className="mt-4 min-w-0 space-y-5"
                                onSubmit={(event) => {
                                    event.preventDefault()
                                    submit()
                                }}
                            >
                                <fieldset className="space-y-2">
                                    <legend className="mb-2 text-sm font-medium">Type</legend>
                                    <div role="radiogroup" aria-label="Bot type" className="grid gap-2 sm:grid-cols-2">
                                        {BOT_CATALOG.map((option) => {
                                            const selected = option.id === kind
                                            return (
                                                <button
                                                    key={option.id}
                                                    type="button"
                                                    role="radio"
                                                    aria-checked={selected}
                                                    onClick={() => chooseKind(option.id)}
                                                    className={`flex min-w-0 items-start gap-2.5 rounded border px-3 py-2 text-left transition-colors ${selected ? 'border-brand-secondary-500/40 bg-brand-secondary-600/20' : 'border-brand-main-600/40 bg-brand-main-800/40 hover:bg-brand-main-800/70'}`}
                                                >
                                                    <BotLogo kind={option.id} size="md" className="mt-0.5" />
                                                    <span className="flex min-w-0 flex-col gap-0.5">
                                                        <span className="flex items-center gap-2">
                                                            <span className="truncate text-sm text-brand-secondary-100">
                                                                {option.name}
                                                            </span>
                                                            {option.hosted && (
                                                                <Badge variant="secondary" className="shrink-0 text-[10px]">
                                                                    Hosted by {option.hosted}
                                                                </Badge>
                                                            )}
                                                        </span>
                                                        <span className="text-[11px] leading-4 text-brand-main-300">
                                                            {option.description}
                                                        </span>
                                                    </span>
                                                </button>
                                            )
                                        })}
                                    </div>
                                </fieldset>
                                <div className="space-y-2">
                                    <Label htmlFor="bot-name">Name</Label>
                                    <Input
                                        id="bot-name"
                                        value={name}
                                        onChange={(event) => {
                                            setName(event.target.value)
                                            setNameEdited(true)
                                        }}
                                        maxLength={64}
                                        required
                                        className={inputClass}
                                    />
                                </div>
                                <SurfaceChecklist kind={kind} value={surfaces} onChange={setSurfaces} idPrefix="connect" />
                                {showRemote && <RemoteSelect remotes={remotes} value={remote} onChange={setRemote} />}
                                <RateLimitField value={rateLimit} onChange={setRateLimit} idPrefix="connect" />
                                {create.isError && (
                                    <p role="alert" className="text-sm text-danger">
                                        Could not connect the bot. {describeBotError(create.error)}
                                    </p>
                                )}
                                <div className="flex justify-end gap-3 border-t border-brand-main-700 pt-4">
                                    <Button type="button" variant="outline" onClick={close} disabled={create.isPending}>
                                        Cancel
                                    </Button>
                                    <Button
                                        type="submit"
                                        disabled={create.isPending || !name.trim() || surfaces.length === 0 || !limit.ok}
                                    >
                                        {create.isPending ? 'Connecting…' : 'Connect bot'}
                                    </Button>
                                </div>
                            </form>
                        </>
                    ) : (
                        <>
                            <DialogTitle ref={topRef}>Set up {created.bot.name}</DialogTitle>
                            <DialogDescription className={mutedClass}>
                                Paste this into {kindEntry(created.bot.kind)?.name ?? 'the bot'}. It shows as connected
                                after its first call.
                            </DialogDescription>
                            <div className="mt-4 min-w-0">
                                <KeyReveal
                                    apiKey={created.key}
                                    apiKeyId={created.bot.api_key_id}
                                    kind={created.bot.kind}
                                    surfaces={created.bot.surfaces}
                                    onCopied={guard.markCopied}
                                />
                            </div>
                            <div className="mt-5 flex justify-end border-t border-brand-main-700 pt-4">
                                <Button onClick={() => guard.request(true)}>Done</Button>
                            </div>
                        </>
                    )}
                </DialogContent>
            </Dialog>
            {guard.confirm}
        </>
    )
}
