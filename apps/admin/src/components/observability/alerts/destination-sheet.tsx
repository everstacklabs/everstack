import { SlackConnection, type SlackGrant } from '@/components/observability/alerts/slack-connection'
import { destinationFor, destinations } from '@/components/observability/alerts/destinations'
import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import {
    LOCKED_KIND_PLAN,
    clearRefusedTargetKind,
    isAlertPlanRefusal,
    noteRefusedTargetKind,
    showAlertPlanError,
    useLockedTargetKinds,
} from '@/lib/alert-plan-error'
import { addAddresses } from '@/lib/alert-email-addresses'
import { EmailAddressInput, addressProblem } from '@/components/observability/alerts/email-address-input'
import { useState, useCallback } from 'react'
import { Button, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { ui } from '@everstack/ui'
import { useCreateNotificationTarget, useUpdateNotificationTarget, useTestNotificationTarget, useOrganizationId } from '@/hooks/observability/use-alerts'
import { useChannels, usePlatformChannels } from '@/hooks/deployments/use-channels'
import { AlertSeverity, NotificationTargetType, type NotificationTarget } from '@/server/alerts'

const { Sheet, SheetHeader, SheetTitle, SheetFooter, Input, Label, Switch, Select, SelectTrigger, SelectValue, SelectContent, SelectItem } = ui
const PLATFORM_ICONS: Record<number, { icon: string; label: string }> = {
    1: { icon: 'simple-icons:discord', label: 'Discord' },
    2: { icon: 'simple-icons:slack', label: 'Slack' },
    3: { icon: 'simple-icons:telegram', label: 'Telegram' },
}

const SELECT_TRIGGER = 'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800 h-8 text-sm'
const SELECT_CONTENT = 'bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const INPUT_CLASS = 'w-full bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm'

/** A quiet mark naming the plan a locked kind needs. */
function PlanBadge({ plan }: { plan: string }) {
    return (
        <span className="rounded border border-brand-main-500 px-1 py-px text-[10px] leading-none font-medium text-brand-main-300">
            {plan}
        </span>
    )
}

type NotificationTargetSheetProps = {
    open: boolean
    onOpenChange: (open: boolean) => void
    mode: 'create' | 'edit'
    target?: NotificationTarget
    allowIncidents?: boolean
    initialType?: NotificationTargetType
    onCreated?: (target: NotificationTarget) => void
}

export function NotificationTargetSheet(props: NotificationTargetSheetProps) {
    return props.open ? <DestinationForm key={props.target?.id ?? props.initialType ?? 'new'} {...props} /> : null
}

function DestinationForm({ open, onOpenChange, mode, target, initialType, onCreated, allowIncidents = true }: NotificationTargetSheetProps) {
    const createTarget = useCreateNotificationTarget()
    const tester = useTestNotificationTarget()
    const updateTarget = useUpdateNotificationTarget()
    const { data: channels } = useChannels({}, target?.targetType === NotificationTargetType.CHANNEL)

    const orgId = useOrganizationId()
    const lockedKinds = useLockedTargetKinds(orgId)

    const [name, setName] = useState(target?.name ?? '')
    const [targetType, setTargetType] = useState<number>(target?.targetType ?? initialType ?? NotificationTargetType.UNSPECIFIED)
    const [credential, setCredential] = useState('')
    const [slackGrant, setSlackGrant] = useState<SlackGrant>()
    const provider = destinationFor(targetType)
    const native = !!provider && 'setup' in provider
    const [channelConfigId, setChannelConfigId] = useState(target?.channelConfigId ?? '')
    const [emailAddresses, setEmailAddresses] = useState<string[]>(target?.emailAddresses ?? [])
    const [emailDraft, setEmailDraft] = useState('')

    const { data: platformChannels, isLoading: platformChannelsLoading } = usePlatformChannels(channelConfigId)
    const [platformChannelRef, setPlatformChannelRef] = useState(target?.platformChannelRef ?? '')
    const [webhookUrl, setWebhookUrl] = useState(target?.webhookUrl ?? '')

    // Clear platform channel ref when channel config changes (so stale IDs from another platform don't persist)
    const handleChannelConfigChange = useCallback((id: string) => {
        setChannelConfigId(id)
        setPlatformChannelRef('')
    }, [])
    const [minSeverity, setMinSeverity] = useState<number>(target?.minSeverity ?? AlertSeverity.WARNING)
    const [enabled, setEnabled] = useState(target?.enabled ?? true)

    const mutation = mode === 'edit' ? updateTarget : createTarget
    const isPending = mutation.isPending || tester.isPending

    const handleClose = () => onOpenChange(false)

    const isEmail = targetType === NotificationTargetType.EMAIL

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()
        e.stopPropagation()
        if (isPending || !name.trim()) return
        let addresses: string[] | undefined
        if (isEmail) {
            // Text still in the address field counts, as if Enter was pressed.
            const result = addAddresses(emailAddresses, emailDraft)
            const problem = addressProblem(result)
            if (problem) {
                toast.error(problem)
                return
            }
            if (result.addresses.length === 0) {
                toast.error('Add at least one email address.')
                return
            }
            setEmailAddresses(result.addresses)
            setEmailDraft('')
            addresses = result.addresses
        }
        const values = {
            name: name.trim(), targetType, minSeverity, enabled,
            channelConfigId: targetType === NotificationTargetType.CHANNEL ? channelConfigId : undefined,
            platformChannelRef: targetType === NotificationTargetType.CHANNEL ? platformChannelRef : undefined,
            webhookUrl: targetType === NotificationTargetType.WEBHOOK ? webhookUrl.trim() : undefined,
            destinationCredential: native && !slackGrant && credential.trim() ? credential.trim() : undefined,
            emailAddresses: addresses,
        }
        try {
            if (mode === 'edit' && target) {
                await updateTarget.mutateAsync({ ...values, id: target.id })
                toast.success('Destination updated')
            } else {
                const response = await createTarget.mutateAsync({ ...values, slackGrant })
                if (response.target) onCreated?.(response.target)
                toast.success('Destination created')
            }
            clearRefusedTargetKind(targetType, orgId)
            handleClose()
        } catch (error) {
            // Updates are checked against the plan too: the kind on every save,
            // the address count whenever addresses are sent.
            if (slackGrant) setSlackGrant(undefined)
            noteRefusedTargetKind(error, targetType, NotificationTargetType.EMAIL, orgId)
            if (showAlertPlanError(error, 'target')) return
            toast.error(mode === 'edit' ? 'Failed to update notification target' : 'Failed to create notification target')
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <FloatingPanelContent compact>
                <SheetHeader>
                    <SheetTitle>{mode === 'edit' ? 'Edit destination' : 'New alert destination'}</SheetTitle>
                    <ui.SheetDescription className="sr-only">Choose where this destination sends alert notifications.</ui.SheetDescription>
                </SheetHeader>

                {/* A plan refusal already has its toast with the link to plans. */}
                {mutation.error && !isAlertPlanRefusal(mutation.error, 'target') && (
                    <div className="rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger mx-4">
                        {(mutation.error as Error).message}
                    </div>
                )}

                {!provider ? (
                    <div className="overflow-y-auto p-4">
                        <p className="mb-4 text-sm text-brand-main-200">Where should alerts be delivered?</p>
                        <div className="grid grid-cols-2 gap-2">
                            {destinations.filter(kind => allowIncidents || kind.type !== NotificationTargetType.PAGERDUTY).map(kind => (
                                <button type="button" key={kind.id} onClick={() => setTargetType(kind.type)}
                                    className="flex min-h-16 items-center gap-2 rounded-lg border border-brand-main-600 px-3 text-left text-sm font-medium text-brand-main-50 hover:bg-brand-main-800 focus-visible:outline-ring">
                                    <Iconify.Icon icon={kind.icon} className="size-5 shrink-0" />
                                    <span>{kind.label}</span>
                                    {lockedKinds.has(kind.type) && <PlanBadge plan={LOCKED_KIND_PLAN} />}
                                </button>
                            ))}
                        </div>
                    </div>
                ) : <form onSubmit={handleSubmit} className="flex-1 flex flex-col min-h-0">
                    <div className="flex-1 overflow-y-auto scrollbar-macos pb-10 px-4">
                        <div className="space-y-4 pt-4">
                            <div className="flex items-center gap-3 border-b border-brand-main-700 pb-4">
                                <span className="grid size-10 place-items-center rounded-lg border border-brand-main-600"><Iconify.Icon icon={provider.icon} className="size-5" /></span>
                                <p className="flex-1 text-sm font-semibold">{provider.label}</p>
                                {mode === 'create' && initialType === undefined && <Button type="button" size="sm" variant="ghost" onClick={() => {
                                    setCredential('')
                                    setSlackGrant(undefined)
                                    createTarget.reset()
                                    tester.reset()
                                    setWebhookUrl('')
                                    setEmailAddresses([])
                                    setEmailDraft('')
                                    setTargetType(NotificationTargetType.UNSPECIFIED)
                                }}>Change</Button>}
                            </div>
                            <div className="space-y-2">
                                <Label htmlFor="destination-name">Destination name</Label>
                                <Input id="destination-name" value={name} onChange={e => setName(e.target.value)}
                                    placeholder="Production on-call" className={INPUT_CLASS} required />
                            </div>
                            {targetType === NotificationTargetType.SLACK && mode === 'create' && <SlackConnection grant={slackGrant} onChange={grant => {
                                setSlackGrant(grant)
                                setCredential('')
                                tester.reset()
                            }} />}
                            {native && !slackGrant && <div className="space-y-2">
                                <Label htmlFor="destination-credential">{provider.field}</Label>
                                <Input id="destination-credential" type="password" autoComplete="new-password" spellCheck={false}
                                    aria-describedby="destination-credential-help" value={credential} onChange={e => { setCredential(e.target.value); tester.reset() }}
                                    placeholder={mode === 'edit' ? 'Leave blank to keep current credential' : provider.field} required={mode === 'create'} className={INPUT_CLASS} />
                                <p id="destination-credential-help" className="text-xs text-brand-main-300">{provider.hint} {'setup' in provider && <a className="underline underline-offset-2" href={provider.setup} target="_blank" rel="noreferrer">Setup guide</a>}</p>
                                {targetType === NotificationTargetType.PAGERDUTY && <p className="text-xs text-brand-main-300">A test opens and resolves a test incident.</p>}
                                <Button type="button" size="sm" variant="outline" disabled={isPending || (!credential.trim() && !target)}
                                    onClick={() => tester.mutate(credential.trim()
                                        ? { draftType: targetType, destinationCredential: credential.trim() }
                                        : target!.id)}>
                                    {tester.isPending ? 'Sending…' : 'Send test'}
                                </Button>
                                <p role="status" className="text-xs text-brand-main-200">{tester.data?.success ? 'Provider accepted the test.' : tester.data?.message || tester.error?.message}</p>
                            </div>}
                            {isEmail && (
                                <div className="space-y-2">
                                    <Label htmlFor="target-email-addresses" className="text-white light:text-brand-main-50 font-medium">Send to</Label>
                                    <EmailAddressInput
                                        id="target-email-addresses"
                                        addresses={emailAddresses}
                                        onChange={setEmailAddresses}
                                        draft={emailDraft}
                                        onDraftChange={setEmailDraft}
                                        disabled={isPending}
                                    />
                                </div>
                            )}

                            {targetType === NotificationTargetType.CHANNEL && (
                                <>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Channel Config</Label>
                                        <Select value={channelConfigId} onValueChange={handleChannelConfigChange}>
                                            <SelectTrigger className={SELECT_TRIGGER}>
                                                <SelectValue placeholder="Select a channel..." />
                                            </SelectTrigger>
                                            <SelectContent className={SELECT_CONTENT}>
                                                {channels?.map(ch => {
                                                    const plat = ch.platform ? PLATFORM_ICONS[ch.platform] : undefined
                                                    return (
                                                        <SelectItem key={ch.id} value={ch.id}>
                                                            <span className="inline-flex items-center gap-1.5">
                                                                {plat && <Iconify.Icon icon={plat.icon} className="h-3.5 w-3.5 shrink-0" />}
                                                                {ch.name}
                                                            </span>
                                                        </SelectItem>
                                                    )
                                                })}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Platform Channel/Room</Label>
                                        {platformChannels && platformChannels.length > 0 ? (
                                            <Select value={platformChannelRef} onValueChange={setPlatformChannelRef}>
                                                <SelectTrigger className={SELECT_TRIGGER}>
                                                    <SelectValue placeholder="Select a channel..." />
                                                </SelectTrigger>
                                                <SelectContent className={SELECT_CONTENT}>
                                                    {platformChannels.map(ch => (
                                                        <SelectItem key={ch.id} value={ch.id}>
                                                            <span className="inline-flex items-center gap-1.5">
                                                                {ch.name}
                                                                <span className="text-white/30 light:text-black/30 text-[10px]">({ch.type})</span>
                                                            </span>
                                                        </SelectItem>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        ) : platformChannelsLoading && channelConfigId ? (
                                            <Input
                                                value=""
                                                disabled
                                                placeholder="Loading channels..."
                                                className={INPUT_CLASS}
                                            />
                                        ) : (
                                            <Input
                                                value={platformChannelRef}
                                                onChange={e => setPlatformChannelRef(e.target.value)}
                                                placeholder="e.g. #alerts or channel ID"
                                                className={INPUT_CLASS}
                                                required
                                            />
                                        )}
                                        <p className="text-xs text-white/30 light:text-black/30">
                                            {platformChannels && platformChannels.length > 0
                                                ? 'Select the channel to send alert notifications to.'
                                                : 'The Slack channel name, Discord channel ID, or Telegram chat ID to send alerts to.'}
                                        </p>
                                    </div>
                                </>
                            )}

                            {targetType === NotificationTargetType.WEBHOOK && (
                                <div className="space-y-2">
                                    <Label className="text-white light:text-brand-main-50 font-medium">Webhook URL</Label>
                                    <Input
                                        type="url"
                                        value={webhookUrl}
                                        onChange={e => setWebhookUrl(e.target.value)}
                                        placeholder="https://hooks.example.com/alerts"
                                        className={INPUT_CLASS}
                                        required
                                    />
                                </div>
                            )}

                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Minimum Severity</Label>
                                <Select value={String(minSeverity)} onValueChange={v => setMinSeverity(Number(v))}>
                                    <SelectTrigger className={SELECT_TRIGGER}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={SELECT_CONTENT}>
                                        <SelectItem value={String(AlertSeverity.CRITICAL)}>Critical only</SelectItem>
                                        <SelectItem value={String(AlertSeverity.WARNING)}>Warning and above</SelectItem>
                                        <SelectItem value={String(AlertSeverity.INFO)}>All (info and above)</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-xs text-white/30 light:text-black/30">Only alerts at or above this severity will be sent to this target.</p>
                            </div>

                            <div className="flex items-center gap-2 pt-2">
                                <Switch checked={enabled} onCheckedChange={setEnabled} />
                                <Label className="text-white light:text-brand-main-50 font-medium">Enabled</Label>
                            </div>
                        </div>
                    </div>

                    <SheetFooter className="flex items-center justify-center px-6 py-2 mt-auto w-full">
                        <div className="flex items-center justify-end gap-2 w-full">
                            <Button
                                type="button"
                                variant="outline"
                                onClick={handleClose}
                                className="text-white light:text-brand-main-50 w-1/2 hover:bg-brand-main-800"
                            >
                                Cancel
                            </Button>
                            <Button
                                type="submit"
                                className="w-1/2"
                                disabled={isPending || !name.trim() || (native && mode === 'create' && !slackGrant && !credential.trim()) || (isEmail && emailAddresses.length === 0 && !emailDraft.trim())}
                            >
                                {isPending
                                    ? (mode ==='edit' ? 'Saving...' : 'Creating...')
                                    : (mode === 'edit' ? 'Save changes' : 'Create destination')}
                            </Button>
                        </div>
                    </SheetFooter>
                </form>}
            </FloatingPanelContent>
        </Sheet>
    )
}
