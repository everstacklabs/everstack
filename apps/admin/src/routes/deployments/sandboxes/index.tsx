import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { OverviewTab, InstancesTab, NetworkTab, SnapshotsTab, VolumesTab, SandboxProvider } from '@/components/deployments/sandbox'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsContent, TabsList, TabsTrigger } = ui

// Inventory-first (Daytona-style). The root holds the sandbox LIST plus
// the account/fleet-level surfaces (overview tiles, gateway network,
// the snapshot + volume catalogs). Everything PER-SANDBOX — terminal,
// files, processes, logs, metrics, ports, events, crons, webhooks,
// settings — lives on the sandbox detail page
// (/deployments/sandboxes/$sandboxId), reached by clicking a row.
const sandboxSearchSchema = z.object({
    tab: z.enum(['instances', 'overview', 'network', 'snapshots', 'volumes']).optional().default('instances'),
})

export const Route = createFileRoute('/deployments/sandboxes/')({
    component: SandboxPage,
    validateSearch: sandboxSearchSchema,
})


function SandboxPage() {
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

}
