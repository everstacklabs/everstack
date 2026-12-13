import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Radio } from 'lucide-react'
import { Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { useChannels, usePlatformChannels } from '@/hooks/deployments/use-channels'
import type { NotifyConfig } from '../../types'

interface Props { config: NotifyConfig; onChange: (config: NotifyConfig) => void }

const FIELD_CLASS = 'bg-brand-main-700/50 border-brand-main-500 text-white light:text-brand-main-50'

export function NotifyConfigForm({ config, onChange }: Props) {
    const target = config.target ?? 'channel'
    const channelConfigId = config.channelConfigId ?? ''
    const { data: channels, isLoading: channelsLoading } = useChannels()
    const { data: platformChannels } = usePlatformChannels(target === 'channel' ? channelConfigId : '')
    const channelRef = config.channelRef ?? ''
    // Offer a picker only when the saved value (if any) is one of the listed channels;
    // otherwise keep the text input so an id typed or written by an agent stays visible.
    const hasPlatformChannels =
        !!platformChannels &&
        platformChannels.length > 0 &&
        (!channelRef || platformChannels.some((ch) => ch.id === channelRef))

    return (
        <div className="space-y-4">
            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Send to</Label>
                <Select
                    value={target}
                    onValueChange={(v) => onChange({ ...config, target: v as NotifyConfig['target'] })}
                >
                    <SelectTrigger className={FIELD_CLASS}>
                        <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                        <SelectItem value="channel">Channel</SelectItem>
                        <SelectItem value="webhook">Webhook</SelectItem>
                    </SelectContent>
                </Select>
            </div>

            {target === 'channel' && (
                <>
                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Channel connection</Label>
                        <Select
                            value={channelConfigId}
                            onValueChange={(v) => onChange({ ...config, channelConfigId: v, channelRef: '' })}
                        >
                            <SelectTrigger className={FIELD_CLASS}>
                                <SelectValue placeholder={channelsLoading ? 'Loading...' : 'Select a channel...'} />
                            </SelectTrigger>
                            <SelectContent>
                                {channels?.map((ch) => (
                                    <SelectItem key={ch.id} value={ch.id}>{ch.name}</SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        {!channelsLoading && (channels?.length ?? 0) === 0 && (
                            <ListEmpty compact icon={Radio} title="No channels">
                                Add a channel to send notifications.
                            </ListEmpty>
                        )}
                    </div>
                    <div className="space-y-1.5">
                        <Label className="text-sm text-brand-main-200">Channel ID</Label>
                        {hasPlatformChannels ? (
                            <Select
                                value={channelRef}
                                onValueChange={(v) => onChange({ ...config, channelRef: v })}
                            >
                                <SelectTrigger className={FIELD_CLASS}>
                                    <SelectValue placeholder="Select a channel..." />
                                </SelectTrigger>
                                <SelectContent>
                                    {platformChannels.map((ch) => (
                                        <SelectItem key={ch.id} value={ch.id}>{ch.name}</SelectItem>
                                    ))}
                                </SelectContent>
                            </Select>
                        ) : (
                            <Input
                                value={channelRef}
                                onChange={(e) => onChange({ ...config, channelRef: e.target.value })}
                                className={FIELD_CLASS}
                                placeholder="e.g. C0123456789"
                            />
                        )}
                        <p className="text-xs text-brand-main-400">The Slack channel, Discord channel ID, or Telegram chat ID.</p>
                    </div>
                </>
            )}

            {target === 'webhook' && (
                <div className="space-y-1.5">
                    <Label className="text-sm text-brand-main-200">Webhook URL</Label>
                    <Input
                        value={config.webhookUrl ?? ''}
                        onChange={(e) => onChange({ ...config, webhookUrl: e.target.value })}
                        className={FIELD_CLASS}
                        placeholder="https://hooks.example.com/notify"
                    />
                    <p className="text-xs text-brand-main-400">The URL is stored in the workflow. Use a channel where possible.</p>
                </div>
            )}

            <div className="space-y-1.5">
                <Label className="text-sm text-brand-main-200">Message</Label>
                <textarea
                    value={config.message ?? ''}
                    onChange={(e) => onChange({ ...config, message: e.target.value })}
                    className="w-full rounded-md bg-brand-main-700/50 border border-brand-main-500 text-white light:text-brand-main-50 text-sm px-3 py-2 min-h-[80px] resize-y placeholder:text-brand-main-400 focus:outline-none focus:ring-2 focus:ring-[var(--es-focus)]"
                    placeholder="The pricing page changed: {{$prev.value}}"
                />
                <p className="text-xs text-brand-main-400">Supports {'{{ }}'} templates.</p>
            </div>
        </div>
    )
}
