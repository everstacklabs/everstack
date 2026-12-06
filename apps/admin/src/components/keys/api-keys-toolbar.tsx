import { useApiKeysTopbar } from '@everstack/admin-core'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'

/**
 * The API keys page's controls: a quiet search and Create API key (+ on a
 * phone). The page itself is admin-core's; they reach it through its top
 * bar store, so the page owns the form Create opens.
 */
export function ApiKeysToolbar({ canManage }: { canManage: boolean }) {
  const search = useApiKeysTopbar((s) => s.search)
  const setSearch = useApiKeysTopbar((s) => s.setSearch)
  const requestCreate = useApiKeysTopbar((s) => s.requestCreate)
  return (
    <>
      <ToolbarSearch
        label="Search API keys"
        placeholder="Search keys"
        value={search}
        onChange={setSearch}
        className="max-md:w-36"
      />
      {canManage && <PrimaryAction label="Create API key" className="h-7" onClick={requestCreate} />}
    </>
  )
}
