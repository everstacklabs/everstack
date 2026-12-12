import { ListError } from '@/components/layout/shell/list-error'
/**
 * The channel list: one row per channel with whether it is connected, its
 * name, platform, the agent it routes to and how it groups conversations.
 * Search and Add channel sit in the product's tab row; this draws the rows,
 * their menu and the list's empty, loading and error states.
 */
import { useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Iconify } from '@everstack/ui/icons'
import { Button, toast } from '@everstack/ui/components'
import { SkelRows } from '@everstack/ui/rows'
import { useChannels, useDeleteChannel, useChannelStatuses } from '@/hooks/deployments/use-channels'
import { useAgents } from '@/hooks/deployments/use-agents'
import { usePermissions } from '@/hooks/auth'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { ChannelConfigSheet } from './channel-config-sheet'
import { ChannelStatus, Platform, SessionMode, type ChannelConfig } from '@/server/channels'
import { usePlanLimit } from '@/hooks/license/use-license-status'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { RowMenu, RowMenuItem } from '@/components/layout/shell/row-menu'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'
import { replayMask } from '@/lib/replay-privacy'

const { Dialog, DialogContent, DialogTitle, DialogDescription, Switch } = ui

const PLATFORMS: Record<number, { label: string; icon: string }> = {
    [Platform.DISCORD]: { label: 'Discord', icon: 'simple-icons:discord' },
    [Platform.SLACK]: { label: 'Slack', icon: 'simple-icons:slack' },
    [Platform.TELEGRAM]: { label: 'Telegram', icon: 'simple-icons:telegram' },
}

const SESSION_MODES: Record<number, string> = {
    [SessionMode.SHARED]: 'Shared',
    [SessionMode.PER_USER]: 'Per user',
    [SessionMode.THREAD]: 'Thread',
}

const STATES: Record<number, { tone: SandboxTone; label: string; busy?: boolean }> = {
    [ChannelStatus.CONNECTED]: { tone: 'ok', label: 'Connected' },
    [ChannelStatus.CONNECTING]: { tone: 'warn', label: 'Connecting', busy: true },
    [ChannelStatus.ERROR]: { tone: 'bad', label: 'Error' },
    [ChannelStatus.DISCONNECTED]: { tone: 'idle', label: 'Disconnected' },
}

function platformOf(channel: ChannelConfig) {
    return PLATFORMS[channel.platform] ?? { label: 'Unknown', icon: 'lucide:circle-help' }
}

export function ChannelList({ query, onQueryChange }: { query: string; onQueryChange: (value: string) => void }) {
    const { data: channels, isLoading, error, refetch } = useChannels()
    const { data: statuses } = useChannelStatuses()
    const { data: agents } = useAgents()
    const deleteMutation = useDeleteChannel()
    const { can } = usePermissions()
    // No local ceiling to fall back on: self-hosted instances have no channel
    // cap, so guessing one here would show an upgrade banner to someone who
    // has nothing to upgrade to. Show a cap only when the gateway reports one.
    const channelLimit = usePlanLimit('CHANNELS')
    const channelCount = channels?.length ?? 0
    const showChannelLimitBanner = channelLimit !== null && channelCount >= channelLimit

    const [creating, setCreating] = useState(false)
    const [deleteTarget, setDeleteTarget] = useState<ChannelConfig | null>(null)
    const [editChannelId, setEditChannelId] = useState<string | null>(null)

    const create = can('resource:create') ? () => setCreating(true) : undefined
    const sourceChannels = channels ?? []

    const agentNameMap = useMemo(() => {
        const map = new Map<string, string>()
        for (const agent of agents ?? []) {
            map.set(agent.id, agent.name)
        }
        return map
    }, [agents])

    const statusMap = useMemo(() => {
        return new Map((statuses ?? []).map((s) => [s.channelId, s.status]))
    }, [statuses])

    const rows = useMemo(() => {
        const term = query.trim().toLowerCase()
        if (!term) return sourceChannels
        return sourceChannels.filter(
            (c) =>
                c.name.toLowerCase().includes(term) ||
                platformOf(c).label.toLowerCase().includes(term) ||
                (c.agentId ? agentNameMap.get(c.agentId) ?? '' : 'dispatcher').toLowerCase().includes(term),
        )
    }, [sourceChannels, query, agentNameMap])

    const handleDelete = async (id: string) => {
        try {
            await deleteMutation.mutateAsync(id)
            setDeleteTarget(null)
            toast.success('Channel deleted')
        } catch {
            toast.error('Could not delete the channel')
        }
    }

    const columns: ColumnConfig<ChannelConfig>[] = [
        {
            id: 'state',
            header: 'State',
            width: 144,
            minWidth: 120,
            render: (channel) => {
                const state = STATES[statusMap.get(channel.id) ?? ChannelStatus.DISCONNECTED] ?? STATES[ChannelStatus.DISCONNECTED]
                return (
                    <StateWord tone={state.tone} busy={state.busy} className="text-sm">
                        {state.label}
                    </StateWord>
                )
            },
        },
        {
            id: 'name',
            header: 'Name',
            sizing: 'fluid',
            minWidth: 180,
            render: (channel) => (
                <span className="truncate text-sm font-medium text-brand-main-50" {...replayMask}>
                    {channel.name}
                </span>
            ),
        },
        {
            id: 'platform',
            header: 'Platform',
            width: 128,
            minWidth: 104,
            render: (channel) => {
                const info = platformOf(channel)
                return (
                    <span className="inline-flex items-center gap-1.5 text-brand-main-200">
                        <Iconify.Icon icon={info.icon} className="size-3.5 text-brand-main-400" />
                        {info.label}
                    </span>
                )
            },
        },
        {
            id: 'agent',
            header: 'Agent',
            width: 184,
            minWidth: 120,
            render: (channel) => {
                if (!channel.agentId) {
                    return (
                        <span className="inline-flex items-center gap-1.5 text-brand-main-200">
                            <Iconify.Icon icon="lucide:route" className="size-3.5 text-brand-main-400" />
                            Dispatcher
                        </span>
                    )
                }
                return (
                    <span className="truncate text-brand-main-200" {...replayMask}>
                        {agentNameMap.get(channel.agentId) ?? channel.agentId.slice(0, 12) + '...'}
                    </span>
                )
            },
        },
        {
            id: 'sessionMode',
            header: 'Sessions',
            width: 112,
            minWidth: 96,
            render: (channel) => (
                <span className="text-brand-main-200">
                    {channel.sessionMode ? SESSION_MODES[channel.sessionMode] ?? '-' : '-'}
                </span>
            ),
        },
        {
            id: 'enabled',
            header: 'Enabled',
            width: 88,
            minWidth: 80,
            render: (channel) => (
                <div data-row-actions>
                    <Switch aria-label="Enabled" checked={channel.enabled} disabled />
                </div>
            ),
        },
        {
            id: 'actions',
            header: '',
            width: 56,
            minWidth: 56,
            maxWidth: 56,
            resizable: false,
            render: (channel) => (
                <div data-row-actions className="flex justify-end">
                    <RowMenu label="Channel actions">
                        <RowMenuItem icon="lucide:square-pen" label="Edit" onSelect={() => setEditChannelId(channel.id)} />
                        <RowMenuItem icon="lucide:trash-2" label="Delete" danger onSelect={() => setDeleteTarget(channel)} />
                    </RowMenu>
                </div>
            ),
        },
    ]

    return (
        <div className="flex h-full min-h-0 w-full flex-1 flex-col overflow-hidden">
            <PageTabsTrailing>
                {(sourceChannels.length > 0 || query) && (
                    <ToolbarSearch
                        value={query}
                        onChange={onQueryChange}
                        placeholder="Search channels"
                        label="Search channels"
                        className="max-md:w-28"
                    />
                )}
                {create && <PrimaryAction compact label="Add channel" className="h-7" onClick={create} />}
            </PageTabsTrailing>

            {showChannelLimitBanner && (
                <div className="flex shrink-0 items-center gap-2 border-b border-warning-border bg-warning-surface px-4 py-2.5">
                    <Iconify.Icon icon="lucide:info" className="size-4 shrink-0 text-warning" />
                    <span className="text-xs text-warning">
                        Channel limit reached ({channelCount}/{channelLimit}). Upgrade your plan to connect more channels.
                    </span>
                    <a
                        href="https://everstack.ai/pricing"
                        target="_blank"
                        rel="noopener noreferrer"
                        className="ml-auto shrink-0 text-xs text-warning underline"
                    >
                        View plans
                    </a>
                </div>
            )}

            {isLoading ? (
                <SkelRows count={5} label="Loading channels" lead="dot" lines={1} meta trail="icon" flush className="es-rule-b" />
            ) : error ? (
                <ListError title="Couldn't load channels" error={error} onRetry={refetch} />
            ) : sourceChannels.length === 0 ? (
                <ListEmpty
                    icon="lucide:message-square"
                    title="No channels yet"
                    action={create && <Button onClick={create}>Add channel</Button>}
                >
                    A channel connects an agent to Discord, Slack or Telegram, so people can talk to it where they already
                    are.
                </ListEmpty>
            ) : rows.length === 0 ? (
                <ListEmpty
                    icon="lucide:search-x"
                    title="No channels match"
                    action={
                        <Button variant="outline" onClick={() => onQueryChange('')}>
                            Show all channels
                        </Button>
                    }
                >
                    Nothing here has those words in its name, platform or agent.
                </ListEmpty>
            ) : (
                <ResponsiveTable
                    tableId="deployments.channels"
                    columns={columns}
                    data={rows}
                    rowKey={(channel) => channel.id}
                    rowClassName="min-h-11"
                    minTableWidth="100%"
                    forceLeftAlign
                />
            )}

            <Dialog open={deleteTarget !== null} onOpenChange={(open) => !open && setDeleteTarget(null)}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete channel</DialogTitle>
                    <DialogDescription className="text-brand-main-200">
                        Delete <strong className="font-medium text-brand-main-50" {...replayMask}>{deleteTarget?.name}</strong>? This disconnects the bot and ends its active sessions.
                    </DialogDescription>
                    <div className="mt-4 flex justify-end gap-3">
                        <Button variant="outline" onClick={() => setDeleteTarget(null)} disabled={deleteMutation.isPending}>
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            onClick={() => deleteTarget && handleDelete(deleteTarget.id)}
                            disabled={deleteMutation.isPending}
                        >
                            {deleteMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>

            <ChannelConfigSheet open={creating} onOpenChange={setCreating} mode="create" />

            <ChannelConfigSheet
                open={editChannelId !== null}
                onOpenChange={(open) => {
                    if (!open) setEditChannelId(null)
                }}
                mode="edit"
                channelId={editChannelId ?? undefined}
            />
        </div>
    )
}
