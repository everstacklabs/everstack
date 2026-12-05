import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import {
    ShellTab,
    LogsTab,
    MetricsTab,
    EventsTab,
    PortsTab,
    CronsTab,
    WebhooksTab,
    FilesTab,
    ProcessesTab,
    SettingsTab,
    RecoveryTab,
    DetailOverview,
    SandboxProvider,
} from '@/components/deployments/sandbox'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const { Tabs, TabsContent, TabsList, TabsTrigger } = ui

// Sandbox detail page (Daytona-style): one sandbox, everything about
// it. The provider is PINNED to the route's sandbox id, so the reused
// tab components (terminal, logs, metrics, ports, crons, webhooks)
// operate on exactly this sandbox and their internal pickers render as
// static labels.

const detailSearchSchema = z.object({
    tab: z
        .enum(['overview', 'terminal', 'files', 'processes', 'logs', 'metrics', 'ports', 'events', 'crons', 'webhooks', 'settings', 'recovery'])
        .optional()
        .default('overview'),
})

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId')({
    component: SandboxDetailPage,
    validateSearch: detailSearchSchema,
})


function SandboxDetailPage() {
    const { sandboxId } = Route.useParams()
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

}
