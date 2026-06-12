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
    DetailOverview,
    SandboxProvider,
} from '@/components/deployments/sandbox'

const { Tabs, TabsContent, TabsList, TabsTrigger } = ui

// Sandbox detail page (Daytona-style): one sandbox, everything about
// it. The provider is PINNED to the route's sandbox id, so the reused
// tab components (terminal, logs, metrics, ports, crons, webhooks)
// operate on exactly this sandbox and their internal pickers render as
// static labels.

const detailSearchSchema = z.object({
    tab: z
        .enum(['overview', 'terminal', 'files', 'processes', 'logs', 'metrics', 'ports', 'events', 'crons', 'webhooks', 'settings'])
        .optional()
        .default('overview'),
})

export const Route = createFileRoute('/deployments/sandboxes/$sandboxId')({
    component: SandboxDetailPage,
    validateSearch: detailSearchSchema,
})

const TAB_TRIGGER_CLASS =
    'relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1'

function SandboxDetailPage() {
    const { sandboxId } = Route.useParams()
    const { tab } = Route.useSearch()
    const navigate = Route.useNavigate()

}
