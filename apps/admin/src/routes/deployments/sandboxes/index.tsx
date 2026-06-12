import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { OverviewTab, InstancesTab, NetworkTab, SnapshotsTab, VolumesTab, SandboxProvider } from '@/components/deployments/sandbox'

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

const TAB_TRIGGER_CLASS =
    'relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1'

function SandboxPage() {
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

}
