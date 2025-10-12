import { AnimatedSizeContainer } from '@/components/animated-size-container';
import { cn } from '@/lib/utils';
import { ClientOnly, useMediaQuery } from '@everstack/ui';
import { ArrowUpRight, BookOpen, ChevronDown, ChevronLeft, Iconify, Lock, type Icon } from '@everstack/ui/icons';
import { Link, useLocation } from '@tanstack/react-router';
import { AnimatePresence, motion } from "framer-motion";
import React, { Suspense, useContext, useMemo, useState, type CSSProperties, type ComponentType, type PropsWithChildren, type ReactNode } from 'react';
import { SideNavContext } from '../main-nav';

export type NavItemCommon = {
    name: string;
    href: `/${string}`;
    exact?: boolean;
    isActive?: (pathname: string, href: string) => boolean;
    badge?: ReactNode;
    arrow?: boolean;
    locked?: boolean;
};

export type NavSubItemType = NavItemCommon;

export type NavItemType = NavItemCommon & {
    icon: Icon | typeof Iconify.Icon | ReactNode;
    items?: NavSubItemType[];
};

export type NavGroupType = {
    name: string;
    icon: Icon | typeof Iconify.Icon | ReactNode;
    href: string;
    active: boolean;
    onClick?: () => void;
    popup?: ComponentType<{
        referenceElement: HTMLElement | null;
    }>;
    badge?: ReactNode;

    description: string;
    learnMoreHref?: string;
};

export type SidebarNavGroups<T extends Record<any, any>> = (
    args: T,
) => NavGroupType[];

export type SidebarNavAreas<T extends Record<any, any>> = Record<
    string,
    (args: T) => {
        title?: string | ReactNode;
        backHref?: string;
        showNews?: boolean; // show news segment – TODO: enable this for Partner Program too
        hideSwitcherIcons?: boolean; // hide workspace switcher + product icons for this area
        direction?: "left" | "right";
        content: {
            name?: string;
            items: NavItemType[];
        }[];
    }
>;

const SIDEBAR_WIDTH = 304;
const SIDEBAR_GROUPS_WIDTH = 64;
const SIDEBAR_AREAS_WIDTH = SIDEBAR_WIDTH - SIDEBAR_GROUPS_WIDTH;

export function SidebarNav<T extends Record<any, any>>({
    groups,
    areas,
    currentArea,
    data,
    toolContent,
    newsContent,
    switcher,
    bottom,
}: {
    groups?: SidebarNavGroups<T>;
    areas: SidebarNavAreas<T>;
    currentArea: string | null;
    data: T;
    toolContent?: ReactNode;
    newsContent?: ReactNode;
    switcher?: ReactNode;
    bottom?: ReactNode;
}) {
    const pathname = useLocation().pathname;
    const isHome = pathname === '/';
}

function NavGroupItem({
    group: {
        icon: Icon,
        href,
        active,
        badge,
        onClick,
        popup: Popup,
    },
}: {
    group: NavGroupType;
}) {
    const [_element, setElement] = useState<HTMLAnchorElement | null>(null);

    return (
        <>
            <div>
                <Link
                    ref={Popup ? setElement : undefined}
                    to={href}
                    onPointerEnter={() => setHovered(true)}
                    onPointerLeave={() => setHovered(false)}
                    onClick={onClick}
                    className={cn(
                        "relative flex size-10 items-center justify-center rounded-sm transition-colors duration-150",
                        "outline-none focus-visible:ring-2 focus-visible:ring-black/50",
                        active
                            ? "bg-brand-secondary-200 font-medium text-brand-secondary-800 hover:bg-brand-secondary-200 active:bg-brand-secondary-200"
                            : "hover:bg-bg-inverted/5 active:bg-bg-inverted/10 text-brand-secondary-100",
                    )}
                >
                    {Icon && (
                        <Iconify.Icon
                            icon={Icon as string}
                            className="text-content-default size-5"
                            data-hovered={hovered}
                        />
                    )}
                    {badge && (
                        <div className="absolute right-0.5 top-0.5 flex size-3.5 items-center justify-center rounded-full bg-blue-600 text-[0.625rem] font-semibold text-white">
                            {badge}
                        </div>
                    )}
                </Link>
            </div>
        </>
    );
}

function NavItem({ item }: { item: NavItemType | NavSubItemType }) {
    const { name, href, exact, isActive: customIsActive, locked } = item;

    const Icon = "icon" in item ? item.icon : undefined;
    const items = "items" in item ? item.items : undefined;


    const pathname = useLocation().pathname;
    const { isMobile } = useMediaQuery();

    const isActive = useMemo(() => {
        if (customIsActive) {
            return customIsActive(pathname, href);
        }

        const hrefWithoutQuery = href.split("?")[0];
        return exact
            ? pathname === hrefWithoutQuery
            : pathname.startsWith(hrefWithoutQuery);
    }, [pathname, href, exact, customIsActive]);

    return (
        <div className='space-y-1 my-0.5'>
            <Link
                to={items ? "." : (href as any)}
                data-active={isActive}
                data-expanded={expanded}
                onPointerEnter={() => !locked && setHovered(true)}
                onPointerLeave={() => !locked && setHovered(false)}
                onClick={(e) => {
                    if (items && !locked) {
                        e.preventDefault();
                        setExpanded((v) => !v);
                    } else if (!locked && (href === "/" || href.includes('/')) && isMobile) {
                        // Close sidebar for any navigation item that has an href (actual links) on mobile
                        setIsOpen(false);
                    }
                }}
                className={cn(
                    "text-brand-main-50 group flex items-center justify-between rounded px-2 py-1.5 text-sm leading-none transition-[background-color,color,font-weight] duration-75",
                    "outline-none focus-visible:ring-2 focus-visible:ring-black/50",
                    isActive && !items
                        ? "bg-brand-secondary-200 font-medium text-brand-secondary-800 hover:bg-brand-secondary-200 active:bg-brand-secondary-200"
                        : locked
                            ? "cursor-not-allowed opacity-75"
                            : "hover:bg-bg-inverted/5 active:bg-bg-inverted/10",
                )}
                aria-disabled={locked}
            >
                <span className="flex items-center gap-2">
                    {locked ? (
                        <Lock className="size-4" />
                    ) : (
                        (() => {
                            if (!Icon) return null;
                            // If a string was provided, treat it as an Iconify icon name
                            if (typeof Icon === 'string') {
                                return (
                                    <Iconify.Icon
                                        icon={Icon as string}
                                        color='currentColor'
                                        className={cn(
                                            "size-4",
                                            !items && "group-data-[active=true]:text-blue-600",
                                        )}
                                        data-hovered={hovered}
                                    />
                                );
                            }
                            // If a valid ReactNode was provided, render it
                            if (React.isValidElement(Icon)) {
                                const currentClass = (Icon.props as any)?.className as string | undefined;
                                return React.cloneElement(Icon as React.ReactElement<any>, {
                                    className: cn(
                                        "size-4",
                                        currentClass,
                                        !items && "group-data-[active=true]:text-blue-600",
                                    ),
                                } as any);
                            }
                            // Otherwise assume it's a React component (e.g. Lucide icon component)
                            const Comp = Icon as ComponentType<{ className?: string }>;
                            return (
                                <Comp
                                    className={cn(
                                        "size-4",
                                        !items && "group-data-[active=true]:text-blue-600",
                                    )}
                                />
                            );
                        })()
                    )}
                    {name}
                </span>
                <span className="ml-2 flex items-center gap-2">
                    {"badge" in item && item.badge && (
                        <span
                            className={cn(
                                "flex items-center justify-center rounded px-1.5 py-0.5 text-xs font-semibold",
                                isActive && !items
                                    ? "bg-blue-600 text-brand-main-700"
                                    : "bg-blue-100 text-blue-600",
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
                    <AnimatedSizeContainer key="submenu" height transition={{ duration: 0.2, ease: 'easeInOut' }}>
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
    );
}

function Area({
    visible,
    direction,
    children,
}: PropsWithChildren<{ visible: boolean; direction: "left" | "right" }>) {
    return (
        <motion.div
            className={cn(
                visible ? "relative" : "absolute inset-0",
                "w-full flex flex-col",
            )}
            style={{ willChange: "transform, opacity" }}
            aria-hidden={!visible ? "true" : undefined}
            inert={!visible}
            initial={{ x: visible ? 0 : direction === "left" ? "-100%" : "100%", opacity: visible ? 1 : 0 }}
            animate={{ x: visible ? 0 : direction === "left" ? "-100%" : "100%", opacity: visible ? 1 : 0 }}
            transition={{ duration: 0.25, ease: "easeInOut" }}
        >
            {children}
        </motion.div>
    );
}