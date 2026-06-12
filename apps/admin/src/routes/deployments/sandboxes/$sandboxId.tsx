import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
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
    useSandboxContext,
} from '@/components/deployments/sandbox'
import { sandboxStatusLabel, isSandboxRunning, isSandboxStopped, isSandboxError } from '@/components/deployments/sandbox/lifecycle'
import {
    useStopSandbox,
    useReviveSandbox,
    useTerminateSandbox,
    useRecoverSandbox,
    useArchiveSandbox,
} from '@/hooks/deployments/use-sandbox'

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

// DetailHeader: identity strip + the single home of lifecycle actions.
function DetailHeader({ sandboxId }: { sandboxId: string }) {
    const { instances, isLoading } = useSandboxContext()
    const inst = instances.find((i) => i.id === sandboxId)

    const stopMutation = useStopSandbox()
    const startMutation = useReviveSandbox()
    const archiveMutation = useArchiveSandbox()
    const recoverMutation = useRecoverSandbox()
    const terminateMutation = useTerminateSandbox()

    const pending =
        stopMutation.isPending ||
        startMutation.isPending ||
        archiveMutation.isPending ||
        recoverMutation.isPending ||
        terminateMutation.isPending

    const running = inst ? isSandboxRunning(inst) : false
    const stopped = inst ? isSandboxStopped(inst) : false
    const errored = inst ? isSandboxError(inst) : false
    const archived = inst?.lifecycleState === 'archived'
    const destroyed = inst?.lifecycleState === 'terminated'

    return (
        <div className="flex items-center gap-3 px-4 py-2.5 border-b border-brand-main-700">
            <Link
                to="/deployments/sandboxes"
                search={{ tab: 'instances' }}
                className="p-1 rounded text-white/55 hover:text-white hover:bg-brand-main-700/60"
                aria-label="Back to sandboxes"
            >
                <Iconify.Icon icon="heroicons:arrow-left" className="size-4" />
            </Link>
            <div className="min-w-0 flex items-center gap-2.5">
                <h1 className="text-sm font-medium text-white truncate">
                    {inst?.name?.trim() || sandboxId}
                </h1>
                {inst && (
                    <span className="inline-flex items-center px-2 py-0.5 rounded text-[11px] font-medium border bg-brand-main-700/50 text-white/70 border-brand-main-600">
                        {sandboxStatusLabel(inst)}
                    </span>
                )}
                {inst && (
                    <span className="text-xs text-white/35 font-mono truncate hidden md:inline">{inst.image}</span>
                )}
                {!inst && !isLoading && (
                    <span className="text-xs text-white/40">not found</span>
                )}
            </div>

            <div className="flex-1" />

            <div className="flex items-center gap-1.5">
                {(stopped || archived) && (
                    <HeaderAction
                        icon="heroicons:play"
                        label="Start"
                        disabled={pending}
                        onClick={() =>
                            startMutation.mutate(sandboxId, {
                                onSuccess: () => toast.success('Start requested'),
                                onError: (e) => toast.error(`Start failed: ${e.message}`),
                            })
                        }
                    />
                )}
                {running && (
                    <HeaderAction
                        icon="heroicons:pause"
                        label="Stop"
                        disabled={pending}
                        onClick={() =>
                            stopMutation.mutate(sandboxId, {
                                onSuccess: () => toast.success('Stop requested'),
                                onError: (e) => toast.error(`Stop failed: ${e.message}`),
                            })
                        }
                    />
                )}
                {stopped && !archived && (
                    <HeaderAction
                        icon="heroicons:archive-box"
                        label="Archive"
                        disabled={pending}
                        onClick={() =>
                            archiveMutation.mutate(sandboxId, {
                                onSuccess: () => toast.success('Archive requested'),
                                onError: (e) => toast.error(`Archive failed: ${e.message}`),
                            })
                        }
                    />
                )}
                {errored && (
                    <HeaderAction
                        icon="heroicons:arrow-path"
                        label="Recover"
                        disabled={pending}
                        onClick={() =>
                            recoverMutation.mutate(sandboxId, {
                                onSuccess: () => toast.success('Recovery started'),
                                onError: (e) => toast.error(`Recover failed: ${e.message}`),
                            })
                        }
                    />
                )}
                {!destroyed && (
                    <HeaderAction
                        icon="heroicons:trash"
                        label="Delete"
                        destructive
                        disabled={pending}
                        onClick={() => {
                            if (!window.confirm('Destroy this sandbox? The workspace and its data will be removed.')) return
                            terminateMutation.mutate(sandboxId, {
                                onSuccess: () => toast.success('Delete requested'),
                                onError: (e) => toast.error(`Delete failed: ${e.message}`),
                            })
                        }}
                    />
                )}
            </div>
        </div>
    )
}

function HeaderAction({
    icon,
    label,
    onClick,
    disabled,
    destructive = false,
}: {
    icon: string
    label: string
    onClick: () => void
    disabled?: boolean
    destructive?: boolean
}) {
    return (
        <button
            onClick={onClick}
            disabled={disabled}
            className={`flex items-center gap-1.5 px-2.5 py-1.5 text-xs rounded border transition-colors disabled:opacity-50 ${
                destructive
                    ? 'border-brand-main-600 text-white/60 hover:text-red-300 hover:border-red-500/40 hover:bg-red-500/10'
                    : 'border-brand-main-600 text-white/75 hover:text-white hover:bg-brand-main-700/60'
            }`}
        >
            <Iconify.Icon icon={icon} className="size-4" />
            {label}
        </button>
    )
}
