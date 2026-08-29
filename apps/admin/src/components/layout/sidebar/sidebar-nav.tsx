import { AnimatedSizeContainer } from '@/components/animated-size-container'
import { cn } from '@/lib/utils'
import { ClientOnly, useMediaQuery, ui } from '@everstack/ui'
import {
    ArrowUpRight,
    BookOpen,
    ChevronDown,
    ChevronLeft,
    Iconify,
    Lock,
    type Icon,
} from '@everstack/ui/icons'
import { Link, useLocation } from '@tanstack/react-router'
import { AnimatePresence, motion } from 'framer-motion'
import React, {
    Suspense,
    useContext,
    useEffect,
    useMemo,
    useState,
    type CSSProperties,
    type ComponentType,
    type PropsWithChildren,
    type ReactNode,
} from 'react'
import { SideNavContext } from '../main-nav'
import { EverstackLogo } from '@/components/brand/everstack-logo'

const { Tooltip, TooltipProvider } = ui

export type NavItemCommon = {
    name: string
    href: `/${string}`
    exact?: boolean
    isActive?: (pathname: string, href: string) => boolean
    badge?: ReactNode
    arrow?: boolean
    locked?: boolean
}

export type NavSubItemType = NavItemCommon

export type NavItemType = NavItemCommon & {
    icon: Icon | typeof Iconify.Icon | ReactNode
    items?: NavSubItemType[]
}

export type NavGroupType = {
    name: string
    icon: Icon | typeof Iconify.Icon | ReactNode
    href: string
    active: boolean
    onClick?: () => void
    popup?: ComponentType<{
        referenceElement: HTMLElement | null
    }>
    badge?: ReactNode
    description?: string
    learnMoreHref?: string
    showTooltip?: boolean
    // Optional custom renderer used when the default icon/link affordance isn't
    // sufficient (e.g. a popover-backed Help button in the bottom group).
    render?: () => ReactNode
}

export type SidebarNavGroups<T extends Record<any, any>> = (
    args: T,
) => NavGroupType[]

export type SidebarNavAreas<T extends Record<any, any>> = Record<
    string,
    (args: T) => {
        title?: string | ReactNode
        backHref?: string
        showNews?: boolean
        hideSwitcherIcons?: boolean
        direction?: 'left' | 'right'
        content: {
            name?: string
            items: NavItemType[]
        }[]
    }
>


export function NavGroupTooltip({
    name,
    description,
    learnMoreHref,
    disabled,
    children,
}: PropsWithChildren<{
    name: string
    description?: string
    learnMoreHref?: string
    disabled?: boolean
}>) {
}

export function SidebarNav<T extends Record<any, any>>({
    groups,
    groupsTop,
    groupsBottom,
    areas,
    currentArea,
    data,
    toolContent,
    newsContent,
    switcher,
    bottom,
}: {
    groups?: SidebarNavGroups<T>
    groupsTop?: SidebarNavGroups<T>
    groupsBottom?: SidebarNavGroups<T>
    areas: SidebarNavAreas<T>
    currentArea: string | null
    data: T
    toolContent?: ReactNode
    newsContent?: ReactNode
    switcher?: ReactNode
    bottom?: ReactNode
}) {
    const pathname = useLocation().pathname
    const isHome = pathname === '/'

    // Auto-collapse sidebar when on studio editor pages
    useEffect(() => {
        const isStudioEditor = pathname === '/deployments/studio/new' ||
            /^\/deployments\/studio\/[^/]+$/.test(pathname)
        setIsAreaCollapsed(isStudioEditor)
    }, [pathname])

    // The displayed area is the hovered area if hovering, otherwise the current active area.
    // On home page, suppress hover-triggered area expansion (no sidebar content to show).
    const displayedArea = isHome ? currentArea : (hoveredArea || currentArea)
}

function NavGroupItem({
    group: {
        icon: Icon,
        href,
        active,
        badge,
        onClick,
        popup: Popup,
        name,
        description,
        learnMoreHref,
        showTooltip = true,
    },
    onHoverChange,
}: {
    group: NavGroupType
    onHoverChange?: (area: string | null) => void
}) {
    const [_element, setElement] = useState<HTMLAnchorElement | null>(null)
    const [hovered, setHovered] = useState(false)

    // Extract area name from href (e.g., "/gateway" -> "gateway")
    const areaName = useMemo(() => {
        const match = href.match(/^\/([^/]+)/)
        return match ? match[1] : null
    }, [href])


    return (
        <>
            <div>
                {showTooltip ? (
                    <NavGroupTooltip
                        name={name}
                        description={description}
                        learnMoreHref={learnMoreHref}
                    >
                        {linkElement}
                    </NavGroupTooltip>
                ) : (
                    linkElement
                )}
            </div>
        </>
    )
}

function NavItem({ item }: { item: NavItemType | NavSubItemType }) {
    const { name, href, exact, isActive: customIsActive, locked } = item

    const Icon = 'icon' in item ? item.icon : undefined
    const items = 'items' in item ? item.items : undefined

    const [hovered, setHovered] = useState(false)
    const [expanded, setExpanded] = useState(false)

    const pathname = useLocation().pathname
    const { isMobile } = useMediaQuery()

    const isActive = useMemo(() => {
        if (customIsActive) {
            return customIsActive(pathname, href)
        }

        const hrefWithoutQuery = href.split('?')[0]
        return exact
            ? pathname === hrefWithoutQuery
            : pathname.startsWith(hrefWithoutQuery)
    }, [pathname, href, exact, customIsActive])

    return (
        <div className="space-y-1 my-0.5">
            <Link
                to={items ? '.' : (href as any)}
                data-active={isActive}
                data-expanded={expanded}
                onPointerEnter={() => !locked && setHovered(true)}
                onPointerLeave={() => !locked && setHovered(false)}
                onClick={(e) => {
                    if (items && !locked) {
                        e.preventDefault()
                        setExpanded((v) => !v)
                    } else if (
                        !locked &&
                        (href === '/' || href.includes('/')) &&
                        isMobile
                    ) {
                        // Close sidebar for any navigation item that has an href (actual links) on mobile
                        setIsOpen(false)
                    }
                }}
                className={cn(
                    'text-brand-main-50 group flex items-center justify-between rounded px-2 py-1.5 text-sm leading-none transition-[background-color,color,font-weight] duration-75 border border-transparent ',
                )}
                aria-disabled={locked}
            >
                <span className="flex items-center gap-2">
                    {locked ? (
                        <Lock className="size-4" />
                    ) : (
                        (() => {
                            if (!Icon) return null
                            // If a string was provided, treat it as an Iconify icon name
                            if (typeof Icon === 'string') {
                                return (
                                    <Iconify.Icon
                                        icon={Icon as string}
                                        color="currentColor"
                                        className={cn(
                                            'size-4',
                                            !items && 'group-data-[active=true]:text-brand-secondary-600',
                                        )}
                                        data-hovered={hovered}
                                    />
                                )
                            }
                            // If a valid ReactNode was provided, render it
                            if (React.isValidElement(Icon)) {
                                const currentClass = (Icon.props as any)?.className as
                                    | string
                                    | undefined
                                return React.cloneElement(
                                    Icon as React.ReactElement<any>,
                                    {
                                        className: cn(
                                            'size-4',
                                            currentClass,
                                            !items && 'group-data-[active=true]:text-brand-secondary-600',
                                        ),
                                    } as any,
                                )
                            }
                            // Otherwise assume it's a React component (e.g. Lucide icon component)
                            const Comp = Icon as ComponentType<{ className?: string }>
                            return (
                                <Comp
                                    className={cn(
                                        'size-4',
                                        !items && 'group-data-[active=true]:text-brand-secondary-600',
                                    )}
                                />
                            )
                        })()
                    )}
                    {name}
                </span>
                <span className="ml-2 flex items-center gap-2">
                    {'badge' in item && item.badge && (
                        <span
                            className={cn(
                                'flex items-center justify-center rounded px-1.5 py-0.5 text-xs font-semibold',
                                isActive && !items
                                    ? 'bg-brand-secondary-800 text-brand-secondary-200'
                                    : 'bg-brand-secondary-500/15 text-brand-secondary-400',
                            )}
                        >
                            {item.badge}
                        </span>
                    )}
                    {items && (
                        <ChevronDown className="size-3.5 text-neutral-500 transition-transform duration-75 group-data-[expanded=true]:rotate-180" />
                    )}
                    {item.arrow && (
                        <ArrowUpRight className="text-content-default size-3.5 transition-transform duration-75 group-hover:-translate-y-px group-hover:translate-x-px" />
                    )}
                </span>
            </Link>

            {items && (
                <AnimatePresence initial={false}>
                    {/* {(isActive || expanded) && ( */}
                    <AnimatedSizeContainer
                        key="submenu"
                        height
                        transition={{ duration: 0.2, ease: 'easeInOut' }}
                    >
                        <div className="pl-px pt-1">
                            <div className="pl-3.5">
                                <div className="flex flex-col gap-0.5 border-l border-neutral-200 text-brand-main-400 pl-2">
                                    {items.map((item) => (
                                        <NavItem key={item.name} item={item} />
                                    ))}
                                </div>
                            </div>
                        </div>
                    </AnimatedSizeContainer>
                    {/* )} */}
                </AnimatePresence>
            )}
        </div>
    )
}

function Area({
    visible,
    direction,
    children,
}: PropsWithChildren<{ visible: boolean; direction: 'left' | 'right' }>) {
}
