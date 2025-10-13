import { type PropsWithChildren } from 'react'
import { MainNav } from './main-nav'
import { AppSidebarNav } from './sidebar/app-sidebar-nav'

type MainLayoutProps = PropsWithChildren<{}>

export function MainLayout({ children }: MainLayoutProps) {
    return (
        <MainNav sidebar={AppSidebarNav}>
            <main className="flex-1 min-h-0 flex flex-col p-4 overflow-y-auto scrollbar-macos">
                {children}
            </main>
        </MainNav>
    )
}