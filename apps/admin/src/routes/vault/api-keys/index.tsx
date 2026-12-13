import { KeyRound } from 'lucide-react'
import { PageSummary } from '@/components/layout/shell/page-summary'
import { ResponsiveTable } from '@/ui/table'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { createFileRoute } from '@tanstack/react-router'
import { ApiKeysPage } from '@everstack/admin-core'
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
        renderTable={({ headers, rows }) => (
          <ResponsiveTable
            tableId="vault.api-keys"
            columns={headers.map((header, index) => ({
              id: index === headers.length - 1 ? 'actions' : header.toLowerCase().replace(/\s+/g, '-'),
              header,
              width: index === headers.length - 1 ? 104 : (COLUMN_WIDTHS[header] ?? 140),
              minWidth: index === 0 ? 220 : index === headers.length - 1 ? 104 : 104,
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
        )}
        renderLoadError={(state) => <ListError title="Couldn't load API keys" {...state} />}
      />
    </>
  )
}
