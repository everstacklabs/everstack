import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ChannelList } from '@/components/deployments/channels/channel-list'

// Search lives in the URL, so a filtered list can be linked and survives
// Back; search and Add channel sit in the tab row.
const channelsSearchSchema = z.object({
    search: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/channels')({
    component: ChannelsPage,
    validateSearch: channelsSearchSchema,
})

function ChannelsPage() {
    const { search = '' } = Route.useSearch()
    const navigate = Route.useNavigate()
    const setQuery = (value: string) =>
        void navigate({ search: (prev) => ({ ...prev, search: value || undefined }), replace: true })

    return <ChannelList query={search} onQueryChange={setQuery} />
}
