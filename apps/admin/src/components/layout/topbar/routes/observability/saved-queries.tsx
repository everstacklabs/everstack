import { type ActionGroup } from '@/components/layout/topbar/types'

// Title only: the views, the filter box and Clear history are the page's own
// toolbar (PageToolbar), which knows whether the open list has anything to
// search.
export const ObservabilitySavedQueriesActions: ActionGroup[] = [
    {
        title: 'Queries',
    },
]
