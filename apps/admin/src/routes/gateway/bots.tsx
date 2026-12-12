import { useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { BotsPanel, type BotsPanelHandle } from '@/components/gateway/bots/bots-panel'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'

export const Route = createFileRoute('/gateway/bots')({
    component: BotsPage,
})

function BotsPage() {
    const panel = useRef<BotsPanelHandle>(null)
    // One list and no views: the page's one action sits at the end of the
    // product tabs, and stays there when the list is empty (the empty list
    // repeats it, as on every list page).

    return (
        <div className="flex h-full w-full flex-col overflow-auto">
            <PageTabsTrailing>
                <PrimaryAction compact label="Connect a bot" className="h-7" onClick={() => panel.current?.connect()} />
            </PageTabsTrailing>
            <BotsPanel ref={panel} inlineConnect={false} />
        </div>
    )
}
