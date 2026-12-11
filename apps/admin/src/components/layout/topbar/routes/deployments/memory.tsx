import { Link, useLocation } from '@tanstack/react-router'
import { type ActionGroup } from '@/components/layout/topbar/types'

function MemoryBreadcrumb() {
    const { pathname } = useLocation()
    const segments = pathname.split('/').filter(Boolean)
    // pathname: /deployments/memory/{collectionName}
    const collectionName = segments.length > 2 ? decodeURIComponent(segments[2]) : ''

    return (
        <div className="flex items-center gap-2">
            <Link
                to="/deployments/memory"
                search={{ tab: 'collections' }}
                className="text-sm font-semibold text-brand-main-300 transition-colors hover:text-brand-main-100"
            >
                Memory
            </Link>
            {collectionName && (
                <>
                    <span className="text-sm text-brand-main-400">/</span>
                    <span className="text-sm font-normal text-brand-main-50">{collectionName}</span>
                </>
            )}
        </div>
    )
}

// The page draws its own row (views, search, Create collection): see
// routes/deployments/memory/index.tsx.
export const DeploymentsMemoryActions: ActionGroup[] = [
    {
        title: 'Memory',
    },
]

// The collection page draws its own row (Add documents, Delete collection):
// see components/deployments/memory/collection-detail.tsx.
export const DeploymentsMemoryDetailActions: ActionGroup[] = [
    {
        title: <MemoryBreadcrumb />,
    },
]
