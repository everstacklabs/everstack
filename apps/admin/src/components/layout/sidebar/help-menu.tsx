import { ui, Iconify } from '@everstack/ui'
import { useGatewayVersion } from '@/hooks/use-gateway-version'

const { Popover, PopoverTrigger, PopoverContent } = ui

type HelpLink = {
    label: string
    href: string
    icon: string
}

const LINKS: HelpLink[] = [
    { label: 'Documentation', href: 'https://docs.everstack.ai', icon: 'hugeicons:book-02' },
    { label: 'Changelog', href: 'https://everstack.ai/changelog', icon: 'hugeicons:note-03' },
    { label: 'Roadmap', href: 'https://everstack.ai/roadmap', icon: 'hugeicons:route-01' },
    { label: 'Feedback', href: 'https://github.com/everstacklabs/everstack/issues/new', icon: 'hugeicons:message-question' },
]

/** Help links and the running version, from the top bar. */
export function HelpMenu() {
    const info = useGatewayVersion()
    const shortCommit = info?.commit ? info.commit.slice(0, 7) : ''
    const versionLabel = info?.version
        ? shortCommit
            ? `${info.version}`
            : info.version
        : 'unknown'

    return (
        <Popover>
            <PopoverTrigger asChild>
                <button
                    type="button"
                    className="hidden h-8 items-center rounded-md px-2.5 text-sm text-brand-main-300 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50 data-[state=open]:text-brand-main-50 sm:flex"
                >
                    Help
                </button>
            </PopoverTrigger>
            <PopoverContent
                side="bottom"
                align="end"
                sideOffset={6}
                className="w-60 p-1.5"
            >
                <div className="flex flex-col">
                    {LINKS.map((link) => (
                        <a
                            key={link.href}
                            href={link.href}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="flex items-center gap-2.5 rounded-md px-2 py-1.5 text-sm text-brand-main-50 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]"
                        >
                            <Iconify.Icon icon={link.icon} className="size-4 text-brand-main-400" />
                            <span className="flex-1">{link.label}</span>
                            <Iconify.Icon
                                icon="hugeicons:arrow-up-right-01"
                                className="size-3.5 text-brand-main-400"
                            />
                        </a>
                    ))}
                </div>
                <div
                    className="mt-1.5 flex items-start justify-between gap-1.5 border-t border-[var(--es-edge)] px-2 pb-1 pt-2 text-xs text-brand-main-400"
                    title={info?.commit || undefined}
                >
                    <span>Version</span>
                    <span className="font-mono text-brand-main-50 truncate">
                        {versionLabel}
                    </span>
                </div>
            </PopoverContent>
        </Popover>
    )
}
