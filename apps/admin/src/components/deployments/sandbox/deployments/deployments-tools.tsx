/**
 * The Deployments tab's controls, in the sandbox's tab row: search and the
 * status filter. Both live in the list's URL.
 */
import { FilterMenu, ToolbarSearch, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import type { ReleaseFilter } from './release-model'

const FILTERS: { value: ReleaseFilter; label: string }[] = [
  { value: 'ready', label: 'Ready' },
  { value: 'failed', label: 'Failed' },
  { value: 'in_progress', label: 'In progress' },
  { value: 'inactive', label: 'Retired or cancelled' },
]

export function DeploymentsTools({
  query,
  show,
  onQuery,
  onShow,
}: {
  query: string
  show: ReleaseFilter | undefined
  onQuery: (value: string) => void
  onShow: (value: ReleaseFilter | undefined) => void
}) {
  const dimensions: FilterDimension[] = [
    {
      key: 'status',
      label: 'Status',
      value: show,
      options: FILTERS,
      onChange: (value) => onShow(value as ReleaseFilter | undefined),
    },
  ]
  return (
    <>
      <ToolbarSearch compact value={query} onChange={onQuery} placeholder="Search deployments" label="Search deployments" />
      <FilterMenu compact dimensions={dimensions} />
    </>
  )
}
