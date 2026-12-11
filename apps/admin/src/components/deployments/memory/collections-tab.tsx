import { CollectionList } from './collection-list'

/** The Collections view; the page owns the create dialog and the search. */
export function CollectionsTab({
    search,
    onCreate,
    onClearSearch,
}: {
    search: string
    onCreate: () => void
    onClearSearch: () => void
}) {
    return <CollectionList search={search} onCreate={onCreate} onClearSearch={onClearSearch} />
}
