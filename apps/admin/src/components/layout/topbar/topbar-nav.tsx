import { cn } from '@/lib/utils'
import { useLocation } from '@tanstack/react-router'
import { useContext } from 'react'
import { SideNavContext } from '../main-nav'
import { Iconify } from '@everstack/ui'
import { TopbarActions } from './topbar-actions'

export function TopbarNav() {
    const sidebarContext = useContext(SideNavContext)
    const { pathname } = useLocation()

    if (pathname === '/') return null;

    return (
        <header className={cn(
            'w-full border-b-[1px] backdrop-blur-2xl border-brand-main-500 rounded-t-lg min-h-12 flex items-center justify-between',
            'sticky top-0 z-10 py-1',
        )}>
            <div className="mx-auto px-3 py-1.5 w-full">
                <div className="flex justify-between items-center">
                    <div className="flex items-center">
                        <button
                            type="button"
                            aria-label="Toggle sidebar"
                            onClick={() => sidebarContext.setIsOpen(true)}
                            className="md:hidden flex items-center justify-center text-brand-main-50 mb-0.5 rounded-sm hover:bg-white/10 focus-visible:ring-2 p-0.5 focus-visible:ring-white/50"
                        >
                            {/* simple hamburger */}
                            <Iconify.Icon icon="fluent:window-20-regular" className="rotate-270 h-5 w-5 text-brand-main-50" />
                        </button>

                    </div>

                    {/* Action buttons for different routes */}
                    <TopbarActions />
                </div>
            </div>
        </header>
    )
}


