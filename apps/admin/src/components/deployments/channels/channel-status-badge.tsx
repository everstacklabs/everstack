import { Iconify } from '@everstack/ui/icons'

// Where a session came from. Informational, so it stays neutral: the
// platform's mark says which one it is, not a brand colour.
const PLATFORM_ICON_MAP: Record<string, { icon: string; label: string }> = {
    discord: { icon: 'simple-icons:discord', label: 'Discord' },
    slack: { icon: 'simple-icons:slack', label: 'Slack' },
    telegram: { icon: 'simple-icons:telegram', label: 'Telegram' },
    admin_ui: { icon: 'lucide:monitor', label: 'UI' },
    api: { icon: 'lucide:code-2', label: 'API' },
}

export function PlatformSourceBadge({ source }: { source: string }) {
    const config = PLATFORM_ICON_MAP[source] ?? PLATFORM_ICON_MAP.admin_ui

    return (
        <span className="inline-flex items-center gap-1.5 text-xs font-medium text-brand-main-400">
            <Iconify.Icon icon={config.icon} className="h-3.5 w-3.5" />
            {config.label}
        </span>
    )
}
