import { useLocation } from '@tanstack/react-router'
import { useMemo, type ReactNode } from 'react'
import {
    SidebarNav,
    type SidebarNavAreas,
    type SidebarNavGroups,
} from './sidebar-nav'

type SidebarNavData = {
    pathname: string
    queryString: string
    showNews?: boolean
    pendingPayoutsCount?: number
    applicationsCount?: number
    submittedBountiesCount?: number
    unreadMessagesCount?: number
    showConversionGuides?: boolean
}

const NAV_GROUPS_TOP: SidebarNavGroups<SidebarNavData> = ({ pathname }) => [
    // {
    //     name: 'Home',
    //     icon: 'hugeicons:home-02',
    //     description: 'Home',
    //     learnMoreHref: 'https://everstack.ai/docs/home',
    //     href: '/',
    //     active: pathname === ('/'),
    // },
    {
        name: 'Observability',
        icon: 'hugeicons:telescope-02',
        description: 'Observability',
        learnMoreHref: 'https://everstack.ai/docs/observability',
        href: '/observability/logs',
        active: pathname.startsWith('/observability'),
    },
    {
        name: 'Gateway',
        icon: 'mingcute:route-line',
        description: 'Gateway',
        learnMoreHref: 'https://everstack.ai/docs/gateway',
        href: '/gateway',
        active: pathname.startsWith('/gateway'),
    },
    {
        name: 'Prompts Manager',
        icon: 'ph:chat-bold',
        description: 'Prompts Manager',
        learnMoreHref: 'https://everstack.ai/docs/prompts',
        href: '/prompts',
        active: pathname.startsWith('/prompts'),
    },
    {
        name: 'Vault',
        icon: 'ph:key-bold',
        description: 'Vault',
        learnMoreHref: 'https://everstack.ai/docs/vault',
        href: '/vault/api-keys',
        active: pathname.startsWith('/vault'),
    },
]

const NAV_GROUPS_BOTTOM: SidebarNavGroups<SidebarNavData> = ({ pathname }) => [
    {
        name: 'Settings',
        icon: 'ph:gear-bold',
        href: '/settings',
        active: pathname.startsWith('/settings'),
    }
]

const NAV_AREAS: SidebarNavAreas<SidebarNavData> = {
    gateway: ({ showNews }) => ({
        title: 'Gateway',
        showNews,
        direction: 'left',
        content: [
            {
                name: 'Configs',
                items: [
                    {
                        name: 'Config',
                        href: '/gateway/config',
                        icon: 'solar:code-outline',
                    },
                ],
            },
        ],
    }),

    prompts: ({ showNews }) => ({
        title: 'Prompts Manager',
        showNews,
        direction: 'left',
        content: [
            {
                name: 'Prompts',
                items: [
                    {
                        name: 'Prompts',
                        href: '/prompts',
                        icon: 'ph:chat-bold',
                    },
                ],
            },
        ],
    }),

    vault: ({ showNews }) => ({
        title: 'Vault',
        showNews,
        direction: 'left',
        content: [
            {
                name: 'API Keys',
                items: [
                    {
                        name: 'API Keys',
                        href: '/vault/api-keys',
                        icon: 'ph:key-bold',
                    },
                ],
            },
            {
                name: 'LLM Providers',
                items: [
                    {
                        name: 'LLM Providers',
                        href: '/vault/llm-providers',
                        icon: 'hugeicons:ai-lock',
                    },
                ],
            },
        ],
    }),

    observability: ({ showNews }) => ({
        title: 'Observability',
        showNews,
        direction: 'left',
        // backHref: '/',
        content: [
            {
                name: 'Logs',
                items: [
                    {
                        name: 'Logs',
                        href: '/observability/logs',
                        icon: 'tabler:logs',
                    },
                ],
            },
            {
                name: 'Metrics',
                items: [
                    {
                        name: 'Metrics',
                        href: '/observability/metrics',
                        icon: 'solar:chart-square-broken',
                    },
                    {
                        name: 'Traces',
                        href: '/observability/traces',
                        icon: 'lucide:list-tree',
                    },
                ],
            },
            {
                name: 'Events',
                items: [
                    {
                        name: 'Events',
                        href: '/observability/events',
                        icon: 'solar:list-outline',
                    },
                ],
            },
        ],
    }),

    settings: ({ showNews }) => ({
        title: 'Settings',
        showNews,
        direction: 'left',
        content: [
            {
                name: 'Workspace',
                items: [
                    {
                        name: 'General',
                        href: '/settings/general',
                        icon: 'hugeicons:settings-03',
                    },
                    {
                    },
                    {
                        name: 'Domain',
                        href: '/settings/domain',
                        icon: 'ph:globe',
                    },
                    {
                        name: 'Integrations',
                        href: '/settings/integrations',
                        icon: 'ri:apps-line',
                    }
                ],
            },
            {
                name: 'AI Gateway',
                items: [
                    {
                        name: 'General',
                        href: '/settings/gateway',
                        icon: 'carbon:gateway-security',
                    },
                    {
                        name: 'Catalog',
                        href: '/settings/catalog',
                        icon: 'hugeicons:catalogue',
                    },
                ],
            }
        ],
    })
}

export const AppSidebarNav = ({
    toolContent,
    newsContent,
}: {
    toolContent?: ReactNode
    newsContent?: ReactNode
}) => {
    const { pathname } = useLocation()

    const data = {
        pathname,
        queryString: '',
        showNews: false,
    }

    const currentArea = useMemo(() => {
        return pathname === '/' ? null : pathname.startsWith('/gateway')
            ? 'gateway'
            : pathname.startsWith('/prompts')
                ? 'prompts'
                : pathname.startsWith('/vault')
                    ? 'vault'
                    : pathname.startsWith('/observability')
                        ? 'observability'
                        : pathname.startsWith('/settings')
                            ? 'settings'
                            : 'observability'
    }, [pathname])

    return (
        <div>
            <SidebarNav
                groupsTop={NAV_GROUPS_TOP}
                groupsBottom={NAV_GROUPS_BOTTOM}
                areas={pathname === '/' ? {} : NAV_AREAS}
                currentArea={currentArea}
                data={data}
                toolContent={toolContent}
                newsContent={newsContent}
            />
        </div>
    )
}
