import { Iconify } from '@everstack/ui/icons'
import { useActiveInstance, useSandboxContext } from './sandbox-context'
import { sandboxStatusLabel } from './lifecycle'
import { useSandboxEvents } from '@/hooks/deployments/use-sandbox'

// DetailOverview: the at-a-glance panel for one sandbox. Facts on the
// left, recent lifecycle events on the right. Lifecycle ACTIONS live
// in the detail page header, not here, so there is exactly one place
// to act.

function formatMinutes(mins?: number): string {
  if (mins === undefined || mins === null) return 'default'
  if (mins < 0) return 'never'
  if (mins === 0) return 'disabled'
  if (mins % 1440 === 0) return `${mins / 1440}d`
  if (mins % 60 === 0) return `${mins / 60}h`
  return `${mins}m`
}

function formatDuration(seconds = 0): string {
  if (seconds < 60) return `${Math.max(0, seconds)}s`
  const hours = Math.floor(seconds / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  return hours > 0 ? `${hours}h ${minutes}m` : `${minutes}m`
}

function formatUsd(value = 0): string {
  if (value <= 0) return '$0.00'
  if (value < 0.01) return '<$0.01'
  return value < 1 ? `$${value.toFixed(3)}` : `$${value.toFixed(2)}`
}

export function DetailOverview() {
  const { activeSandboxId } = useSandboxContext()
  const { instance: inst, loading } = useActiveInstance()
  const { data: eventsData } = useSandboxEvents(activeSandboxId, { limit: 12 })

  if (!inst) {
    if (loading) return null
    return (
      <div className="flex items-center justify-center h-full text-sm text-white/50 light:text-black/50">
        Sandbox not found.
      </div>
    )
  }

  const config = (inst.config ?? {}) as Record<string, unknown>
  const cpu = config.cpu_limit ?? config.cpuLimit
  const memoryMb = config.memory_mb ?? config.memoryMB
  const diskMb = config.disk_mb ?? config.diskMB

}
