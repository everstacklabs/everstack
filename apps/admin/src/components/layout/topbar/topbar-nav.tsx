import { cn } from '@/lib/utils'
import { useLocation } from '@tanstack/react-router'
import { useContext } from 'react'
import { SideNavContext } from '../main-nav'
import { Iconify } from '@everstacklabs/ui'
import { TopbarActions } from './topbar-actions'

export function TopbarNav() {
    const sidebarContext = useContext(SideNavContext)
    const { pathname } = useLocation()

    // Hide topbar on root and studio canvas views (which have their own toolbar)
    const isStudioCanvas = /^\/deployments\/studio\/.+/.test(pathname)
    if (pathname === '/' || isStudioCanvas) return null;

}


