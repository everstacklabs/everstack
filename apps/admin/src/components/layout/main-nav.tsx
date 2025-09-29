import { cn } from '@/lib/utils'
import {
    createContext,
    type Dispatch,
    type ReactNode,
    type SetStateAction,
    useState,
    useEffect,
} from 'react'
import { TopbarNav } from './topbar/topbar-nav'

type SideNavContext = {
    isOpen: boolean
}

export const SideNavContext = createContext<SideNavContext>({
    isOpen: false,
    setIsOpen: () => { },
})

export const MainNav = ({
    children,
    sidebar: Sidebar,
    toolContent,
    newsContent,
}: PropsWithChildren<{
    sidebar: ComponentType<{
        toolContent?: ReactNode
        newsContent?: ReactNode
    }>
}>) => {

    // Prevent body scroll when side nav is open
    useEffect(() => {
        document.body.style.overflow = isOpen && isMobile ? "hidden" : "auto";
    }, [isOpen, isMobile]);

    // Close side nav when pathname changes (only for area nav items, handled in NavItem)
    // useEffect(() => {
    //     setIsOpen(false);
    // }, [pathname]);

}