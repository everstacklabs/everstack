import { NotificationTargetType as Type } from '@everstack/proto/everstack/alerts/v1/alerts_pb'

export const destinations = [
    { id: 'email', type: Type.EMAIL, label: 'Email', icon: 'lucide:mail', field: 'Recipients', hint: 'Deliver alerts to email recipients.' },
    { id: 'slack', setup: 'https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/', type: Type.SLACK, label: 'Slack', icon: 'simple-icons:slack', field: 'Incoming webhook URL', hint: 'Use the incoming webhook for the Slack channel that should receive alerts.' },
    { id: 'discord', setup: 'https://support.discord.com/hc/en-us/articles/228383668-Intro-to-Webhooks', type: Type.DISCORD, label: 'Discord', icon: 'simple-icons:discord', field: 'Webhook URL', hint: 'Copy the webhook URL from the Discord channel’s integration settings.' },
    { id: 'teams', setup: 'https://support.microsoft.com/en-us/office/create-incoming-webhooks-with-workflows-for-microsoft-teams-8ae491c7-0394-4861-ba59-055e33f75498', type: Type.TEAMS, label: 'Microsoft Teams', icon: 'mdi:microsoft-teams', field: 'Workflow URL', hint: 'Use a Teams workflow that posts incoming webhook requests to your channel.' },
    { id: 'google-chat', setup: 'https://developers.google.com/workspace/chat/quickstart/webhooks', type: Type.GOOGLE_CHAT, label: 'Google Chat', icon: 'simple-icons:googlechat', field: 'Incoming webhook URL', hint: 'Copy the incoming webhook URL from the Google Chat space.' },
    { id: 'pagerduty', setup: 'https://support.pagerduty.com/main/docs/services-and-integrations', type: Type.PAGERDUTY, label: 'PagerDuty', icon: 'simple-icons:pagerduty', field: 'Routing key', hint: 'Use the Events API v2 integration key from your PagerDuty service.' },
    { id: 'webhook', type: Type.WEBHOOK, label: 'Webhook', icon: 'lucide:webhook', field: 'Endpoint URL', hint: 'Deliver a JSON payload to your HTTP endpoint.' },
] as const

export const agentChannel = { id: 'channel', type: Type.CHANNEL, label: 'Agent channel', icon: 'lucide:messages-square', field: 'Channel', hint: 'Send through an existing agent connection.' } as const

export function destinationFor(type: number) {
    return type === Type.CHANNEL ? agentChannel : destinations.find(destination => destination.type === type)
}

export function targetTypeLabel(type: number) {
    return destinationFor(type)?.label ?? 'Unknown destination'
}
