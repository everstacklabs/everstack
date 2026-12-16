import { useState, type ReactNode } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useSession } from '@/hooks/auth/use-auth'
import { SANDBOX_INSTANCES_KEY } from '@/hooks/deployments/use-sandbox'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import { resolveSandboxPricing } from '@/lib/sandbox-pricing'
import { resizeSandbox, type SandboxInstance, type SandboxMachineSizeOption as Size } from '@/server/sandbox'
import { hourlyEstimate } from './create-request'
import { sandboxSpec, specWords } from './sandbox-model'
import { useSandboxBilled } from './use-sandbox-billed'
import { SettingsSelect } from './settings-rows'

const { Button } = ui

type RenderEstimate = (next: Size) => ReactNode

export function SavedSize({ instance, sizes, showPrices = true, unavailable = null, renderEstimate }: {
  renderEstimate?: RenderEstimate
  instance: SandboxInstance; sizes: Size[]; showPrices?: boolean; unavailable?: ReactNode
}) {
  const spec = sandboxSpec(instance)
  const available = sizes.filter((s) => s.diskMb === spec.diskMb)
  const current = available.find((s) => s.cpu === spec.cpu && s.memoryMb === spec.memoryMb)
  if (!instance.resizeRevision || !spec.cpu || !spec.memoryMb || !spec.diskMb ||
      instance.continuity?.saveState !== 'verified' || instance.billingStartedAt ||
      !available.some((s) => s.id !== current?.id)) return unavailable
  return (
    <SizePicker key={instance.id + instance.resizeRevision} revision={instance.resizeRevision} id={instance.id}
      showPrices={showPrices} renderEstimate={renderEstimate} sizes={available}
      current={current ?? { id: '', cpu: spec.cpu, memoryMb: spec.memoryMb, diskMb: spec.diskMb }} />
  )
}

function SizePicker({ id, revision, current, sizes, showPrices, renderEstimate }: {
  renderEstimate?: RenderEstimate
  id: string; revision: string; current: Size; sizes: Size[]; showPrices: boolean
}) {
  const [chosen, choose] = useState(current.id)
  const { data: session } = useSession()
  const org = session?.user?.organizations?.[0]?.id ?? ''
  const client = useQueryClient()
  const billed = useSandboxBilled() && showPrices
  const { data: features } = useRuntimeConfigSection('features')
  const pricing = resolveSandboxPricing(features?.config)
  const next = sizes.find((s) => s.id === chosen && chosen !== current.id)
  const rate = (s: Size) => {
    const cost = hourlyEstimate(s, pricing, '')
    return new Intl.NumberFormat('en-US', {
      style: 'currency', currency: /^[A-Za-z]{3}$/.test(pricing.currency) ? pricing.currency : 'USD', minimumFractionDigits: 2, maximumFractionDigits: 6,
    }).format(cost)
  }
  const save = useMutation({
    mutationFn: (size: Size) => resizeSandbox(id, revision, size),
    retry: false,
    onSuccess: () => toast.success('Size saved for the next start'),
    onSettled: async () => {
      await Promise.all([
        client.invalidateQueries({ queryKey: [...SANDBOX_INSTANCES_KEY, org] }),
        client.invalidateQueries({ queryKey: ['sandbox-instance', org, id] }),
      ])
    },
  })
  return (
    <div className="es-rule-t flex min-w-0 basis-full flex-wrap items-center gap-x-5 gap-y-3 pt-3">
      <div className="min-w-0 flex-[1_1_16rem] wrap-anywhere">
        <h3 className="text-[13px] font-medium text-brand-main-100">Size on next start</h3>
        <p className="mt-1 text-xs leading-5 text-brand-main-400" aria-live="polite">
          {next ? <>{specWords(current)} → {specWords(next)}. {billed && pricing.enabled && <>Estimated hourly rate {rate(current)} → {rate(next)}. </>}</> : null}
          Your saved workspace and disk size stay the same.{billed && ' Compute billing resumes when you start.'}
        </p>
        {next && renderEstimate?.(next)}
        {save.isError && <p role="alert" className="mt-1 text-xs text-danger">Could not save the size. Check the latest state and plan before retrying.</p>}
      </div>
      <div className="flex min-w-0 max-w-full flex-wrap items-center gap-2 max-sm:w-full">
        <SettingsSelect label="Size on next start" value={chosen || undefined} disabled={save.isPending}
          placeholder="Choose size" options={sizes.map((s) => ({ value: s.id, label: `${s.id} · ${specWords(s)}` }))}
          onChange={(value) => { choose(value); save.reset() }} />
        <Button size="sm" variant="outline" disabled={!next || save.isPending} onClick={() => next && save.mutate(next)}>
          {save.isPending ? 'Saving…' : 'Save size'}
        </Button>
      </div>
    </div>
  )
}
