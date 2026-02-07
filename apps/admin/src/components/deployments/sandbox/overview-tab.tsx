import { useSandboxOverview } from '@/hooks/deployments/use-sandbox'
import { Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'

export function OverviewTab() {
    const { data: overview, isLoading, error } = useSandboxOverview()

    if (isLoading) {
        return (
            <div className="flex-1 flex items-center justify-center text-white/70">
                <Loader loaderText="Loading sandbox overview..." />
            </div>
        )
    }

    if (error) {
        return (
            <div className="flex-1 flex items-center justify-center text-red-400">
                Error loading overview: {error.message}
            </div>
        )
    }

    if (!overview) {
        return (
            <div className="flex-1 flex flex-col items-center justify-center text-white/50 gap-2">
                <Iconify.Icon icon="heroicons:cube-transparent" className="size-12 text-white/30" />
                <p>Sandbox feature is not available</p>
                <p className="text-sm text-white/30">Docker or Firecracker backend is required</p>
            </div>
        )
    }

    const usagePercent = overview.maxSandboxes > 0
        ? (overview.runningInstances / overview.maxSandboxes) * 100
        : 0

    return (
        <div className="p-4 space-y-6 overflow-y-auto">
            {/* Status */}
            <div className="flex items-center gap-3">
                <div className={`w-3 h-3 rounded-full ${overview.healthy ? 'bg-green-500' : 'bg-red-500'}`} />
                <span className="text-sm font-medium text-white">
                    {overview.healthy ? 'Healthy' : 'Unhealthy'}
                </span>
                <span className="text-xs text-white/50 ml-2">
                    Backend: {overview.backend}
                </span>
            </div>

            {/* Instance Usage */}
            <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-3">
                <h3 className="text-sm font-medium text-white/80">Instance Usage</h3>
                <div className="flex items-baseline gap-2">
                    <span className="text-3xl font-bold text-white">{overview.runningInstances}</span>
                    <span className="text-sm text-white/50">/ {overview.maxSandboxes} max</span>
                </div>
                <div className="w-full bg-brand-main-700 rounded-full h-2">
                    <div
                        className="bg-brand-secondary-500 h-2 rounded-full transition-all"
                        style={{ width: `${Math.min(usagePercent, 100)}%` }}
                    />
                </div>
                <p className="text-xs text-white/40">
                    {overview.totalInstances} total instances ({overview.runningInstances} running)
                </p>
            </div>

            {/* Resource Limits */}
            <div className="bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-4 space-y-3">
                <h3 className="text-sm font-medium text-white/80">Resource Limits</h3>
                <div className="grid grid-cols-2 gap-4">
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max CPU</p>
                        <p className="text-lg font-semibold text-white">{overview.maxCpu} cores</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max Memory</p>
                        <p className="text-lg font-semibold text-white">{overview.maxMemoryMb} MB</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Max Sandboxes</p>
                        <p className="text-lg font-semibold text-white">{overview.maxSandboxes}</p>
                    </div>
                    <div>
                        <p className="text-xs text-white/50 uppercase">Backend</p>
                        <p className="text-lg font-semibold text-white capitalize">{overview.backend}</p>
                    </div>
                </div>
            </div>
        </div>
    )
}
