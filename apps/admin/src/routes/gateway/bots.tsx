import { useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { BotsPanel, type BotsPanelHandle } from '@/components/gateway/bots/bots-panel'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { useBots } from '@/hooks/gateway/use-bots'

export const Route = createFileRoute('/gateway/bots')({
    component: BotsPage,
})

function BotsPage() {
    const bots = useBots()
    const panel = useRef<BotsPanelHandle>(null)
    // One list and no views: the page's one action sits at the end of the
    // product tabs. With no bots yet, the empty list offers it instead.
    const hasBots = (bots.data?.length ?? 0) > 0

    return (
        <div className="flex h-full w-full flex-col overflow-auto">
            {hasBots && (
                <PageTabsTrailing>
                    <PrimaryAction label="Connect a bot" className="h-7" onClick={() => panel.current?.connect()} />
                </PageTabsTrailing>
            )}
            <BotsPanel ref={panel} inlineConnect={false} />
        </div>
    )
}
