import { cn } from '@/lib/utils'
import { useLocation } from '@tanstack/react-router'
import { useContext, useMemo } from 'react'
import { SideNavContext } from '../main-nav'
import { Iconify } from '@everstack/ui'

export function TopbarNav() {
    const sidebarContext = useContext(SideNavContext)
    const { pathname } = useLocation()
    const pageTitle = useMemo(() => {
        return pathname.split('/').pop()
    }, [pathname])

    if (pathname === '/') return null;

    return (
        <header className={cn(
            'z-40 w-full border-b-[1px] border-brand-main-500 rounded-tl-lg',
        )}>
            <div className="mx-auto px-3 py-3">
                <div className="flex justify-start items-center">
                    <button
                        type="button"
                        aria-label="Toggle sidebar"
                        onClick={() => sidebarContext.setIsOpen(true)}
                        className="md:hidden flex items-center justify-center text-brand-main-50 mb-0.5 rounded-sm hover:bg-white/10 focus-visible:ring-2 p-0.5 focus-visible:ring-white/50"
                    >
                        {/* simple hamburger */}
                        <Iconify.Icon icon="fluent:window-20-regular" className="rotate-270 h-5 w-5 text-brand-main-50" />
                    </button>

                    <div className="flex items-center ml-2 text-lg font-semibold">
                        {pageTitle?.charAt(0).toUpperCase() as string + pageTitle?.slice(1)}
                    </div>
                </div>
            </div>
        </header>
    )
}


