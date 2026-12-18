import { useMemo } from 'react'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { ResponsiveTable, type ColumnConfig, type SortDirection } from './table'

const rows = [0, 1, 2, 3, 4]
const widths = ['w-16', 'w-10', 'w-14', 'w-12']

/** Use the table's own column widths, saved layout and narrow record view.
 * Never call a data renderer or expose synthetic records as interactions. */
export function LoadingTable<T>({ columns, tableId, label, identityColumn, sort }: {
  columns: ColumnConfig<T>[]
  tableId: string
  label: string
  identityColumn?: string
  sort?: { column: string, direction: SortDirection }
}) {
  const placeholders = useMemo<ColumnConfig<number>[]>(() =>
    columns.map(({ id, header, width, defaultWidth, minWidth, maxWidth, sizing, grow, mobilePrimary, align, sortable }, index) => ({
      id, header, width, defaultWidth, minWidth, maxWidth, sizing, grow, mobilePrimary, align, sortable,
      render: (row) => id === identityColumn ? (
        <div className="flex min-h-8 min-w-0 items-center gap-2.5">
          <SkelBlock className="size-7 shrink-0" />
          <div className="min-w-0 flex-1 space-y-2">
            <SkelLine className={row % 2 ? 'w-20 max-w-full' : 'w-28 max-w-full'} />
            <SkelLine className="h-2 w-36 max-w-full opacity-60" />
          </div>
        </div>
      ) : (
        <div className="flex h-5 items-center">
          <SkelLine className={widths[(row + index) % widths.length] + ' max-w-full'} />
        </div>
      ),
    })), [columns, identityColumn])
  return (
    <div role="status" aria-label={label} className="min-h-0 min-w-0 flex-1 overflow-hidden">
      <div aria-hidden inert className="h-full [&_details]:invisible">
        <ResponsiveTable
          tableId={tableId}
          columns={placeholders}
          data={rows}
          minTableWidth="100%"
          enableResizing={false}
          sortColumn={sort?.column}
          sortDirection={sort?.direction}
          onSortChange={sort ? () => {} : undefined}
        />
      </div>
    </div>
  )
}
