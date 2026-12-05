import { useMemo } from 'react'
import { useSandboxMachines, useSandboxOverview, useSandboxTemplates } from '@/hooks/deployments/use-sandbox'
import type { SandboxTemplate } from '@/server/sandbox'
import type { DraftLimits } from './command-line'

/**
 * What a new sandbox can be here: the images, and either the gateway's fixed
 * sizes or the most CPU and memory it allows. Shared by the empty state and
 * the draft page so both offer, and fall back to, the same things.
 */
export function useSandboxDraftOptions(): {
  templates: SandboxTemplate[]
  limits: DraftLimits
  /** CPU and memory come as fixed pairs. */
  fixedSizes: boolean
  /** Sent back on create where sizes are fixed. */
  machineClass: string
  /** Templates and limits have both answered. */
  ready: boolean
} {
  const templates = useSandboxTemplates()
  const machines = useSandboxMachines()
  const overview = useSandboxOverview()
  const sizes = machines.data?.sizes
  const maxCpu = Number(overview.data?.maxCpu ?? 0) || undefined
  // The gateway sends 64-bit counts as text.
  const maxMemoryMb = Number(overview.data?.maxMemoryMb ?? 0) || undefined
  const limits = useMemo<DraftLimits>(() => ({ sizes: sizes ?? [], maxCpu, maxMemoryMb }), [sizes, maxCpu, maxMemoryMb])
  return {
    templates: templates.data ?? [],
    limits,
    fixedSizes: limits.sizes.length > 0,
    machineClass: limits.sizes.length > 0 ? (machines.data?.machineClass ?? '') : '',
    ready: !templates.isLoading && !machines.isLoading && !overview.isLoading,
  }
}
