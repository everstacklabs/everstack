import { KeyRound } from 'lucide-react'
import { PageSummary } from '@/components/layout/shell/page-summary'
import { ResponsiveTable } from '@/ui/table'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { createFileRoute } from '@tanstack/react-router'
import { ApiKeysPage } from '@everstack/admin-core'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import type { ReactNode } from 'react'
import { apiKeysClient } from '@/server/api-keys'
import { ApiKeysToolbar, useCanManageApiKeys } from '@/components/keys'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'


/** Fixed column widths by header; the key column takes the rest. */
const COLUMN_WIDTHS: Record<string, number> = {
  Key: 280,
  Type: 130,
  Permissions: 150,
  Expires: 110,
  'Last used': 110,
  'Calls this month': 156,
  'Spend this month': 160,
}

type KeyRow = { id: string; cells: ReactNode[] }

/** The keys table, loaded or as placeholders. */
function KeysTable({ headers, rows }: { headers: string[]; rows: KeyRow[] }) {
  return (
    <ResponsiveTable
      tableId="vault.api-keys"
      columns={headers.map((header, index) => ({
        id: index === headers.length - 1 ? 'actions' : header.toLowerCase().replace(/\s+/g, '-'),
        header,
        width: index === headers.length - 1 ? 104 : (COLUMN_WIDTHS[header] ?? 140),
        minWidth: index === 0 ? 220 : 104,
        sizing: index === 0 ? 'fluid' : 'fixed',
        align: index === headers.length - 1 ? 'right' : 'left',
        truncate: index !== headers.length - 1,
        render: (row) => row.cells[index],
      }))}
      data={rows}
      rowKey={(row) => row.id}
      minTableWidth="100%"
      emptyMessage="No matching API keys."
    />
  )
}

// Varied so the placeholder rows do not read as identical bars.
const NAME_W = ['w-40', 'w-28', 'w-48', 'w-32']
const ID_W = ['w-36', 'w-32', 'w-40', 'w-28']

/** Placeholder rows in the anatomy of a loaded key row: icon, name, masked id, then one short value per column. */
function placeholderRows(headers: string[]): KeyRow[] {
  return NAME_W.map((nameW, i) => ({
    id: `placeholder-${i}`,
    cells: headers.map((header, index) => {
      if (index === 0) {
        return (
          <div className="flex min-w-0 items-center gap-3">
            <SkelBlock className="size-8 shrink-0" />
            <div className="min-w-0 space-y-2">
              <SkelLine className={nameW} />
              <SkelLine className={`h-2 ${ID_W[i]}`} />
            </div>
          </div>
        )
      }
      if (index === headers.length - 1) return <SkelBlock className="ml-auto h-7 w-16" />
      if (header === 'Permissions') return <SkelBlock className="h-5 w-9" />
      return <SkelLine className={header === 'Type' ? 'w-24' : 'w-12'} />
    }),
  }))
}

export const Route = createFileRoute('/vault/api-keys/')({ component: Vault })

function Vault() {
  const canManage = useCanManageApiKeys()
  return (
    <>
      {/* One list and no views: its controls sit at the end of the product tabs. */}
      <PageTabsTrailing>
        <ApiKeysToolbar canManage={canManage} />
      </PageTabsTrailing>
      <ApiKeysPage
        client={apiKeysClient}
        canManage={canManage}
        emptyState={
          <ListEmpty icon={KeyRound} title="No API keys">
            {canManage ? 'Create a key for each application to track usage and control access.' : 'An administrator can create a key for each application.'}
          </ListEmpty>
        }
        renderSummary={({ count, active, calls, spend }) => (
          <PageSummary className="es-rule-b">
            <strong>{count}</strong>, {active} active. {calls} calls this month{spend ? `, ${spend} inference spend` : ''}.
          </PageSummary>
        )}
        renderTable={({ headers, rows }) => <KeysTable headers={headers} rows={rows} />}
        renderLoading={({ headers }) => (
          <div role="status" aria-label="Loading API keys">
            <PageSummary className="es-rule-b">
              <span className="flex h-5 items-center"><SkelLine className="w-72" /></span>
            </PageSummary>
            <KeysTable headers={headers} rows={placeholderRows(headers)} />
          </div>
        )}
        renderLoadError={(state) => <ListError title="Couldn't load API keys" {...state} />}
      />
    </>
  )
}
