import { useEffect, useMemo, useState } from 'react'
import {
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { type FeaturesConfig } from './types'

interface SandboxFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
  isSelfHosted?: boolean
}

type BillingUnit = 'gib_hour' | 'gib_second'

function formatCurrency(amount: number, currency: string): string {
  const decimals = Math.abs(amount) >= 1 ? 2 : 4
  if (currency === 'USD') {
    return new Intl.NumberFormat('en-US', {
      style: 'currency',
      currency: 'USD',
      minimumFractionDigits: decimals,
      maximumFractionDigits: decimals,
    }).format(amount)
  }
  return `${currency} ${new Intl.NumberFormat('en-US', {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  }).format(amount)}`
}

function formatNumber(value: number, decimals = 2): string {
  if (!Number.isFinite(value)) return '0'
  return value.toFixed(decimals)
}

function formatRate(amount: number, currency: string, decimals = 4): string {
  if (currency === 'USD') {
    return `$${amount.toFixed(decimals)}`
  }
  return `${currency} ${amount.toFixed(decimals)}`
}

function withCurrentOption(options: number[], current: number): number[] {
  if (!Number.isFinite(current)) return options
  if (options.includes(current)) return options
  return [...options, current].sort((a, b) => a - b)
}

function SectionHeader({
  title,
  description,
  open,
  onToggle,
}: {
  title: string
  description: string
  open: boolean
  onToggle: () => void
}) {
  return (
    <CollapsibleTrigger
      onClick={onToggle}
      className="flex items-center justify-between w-full py-2.5 group"
    >
      <div className="text-left">
        <h4 className="text-sm font-semibold text-white">{title}</h4>
        <p className="text-xs text-brand-main-200 mt-0.5">{description}</p>
      </div>
      <Iconify.Icon
        icon="mdi:chevron-down"
        className={`h-5 w-5 text-brand-main-300 transition-transform duration-200 ${open ? 'rotate-180' : ''}`}
      />
    </CollapsibleTrigger>
  )
}

function Field({
  label,
  hint,
  children,
}: {
  label: string
  hint?: string
  children: React.ReactNode
}) {
  return (
    <div className="flex flex-col">
      <Label className="text-brand-main-300 text-xs mb-1.5">{label}</Label>
      {children}
      {hint ? (
        <p className="text-[11px] text-brand-main-300 mt-1.5">{hint}</p>
      ) : (
        <div className="h-[18px]" />
      )}
    </div>
  )
}

function SwitchField({
  label,
  hint,
  checked,
  onCheckedChange,
}: {
  label: string
  hint?: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <div className="flex flex-col">
      <Label className="text-brand-main-300 text-xs mb-1.5">{label}</Label>
      <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 h-9">
        {hint && <p className="text-[11px] text-brand-main-300">{hint}</p>}
        {!hint && <span />}
        <Switch checked={checked} onCheckedChange={onCheckedChange} />
      </div>
      <div className="h-[18px]" />
    </div>
  )
}

export function SandboxForm({
  config,
  onChange,
  isSelfHosted = true,
}: SandboxFormProps) {
  const [billingUnit, setBillingUnit] = useState<BillingUnit>('gib_hour')
  const [openSections, setOpenSections] = useState<Record<string, boolean>>({
    general: true,
    backend: true,
    network: false,
    portExposure: false,
    estimateBreakdown: false,
  })

  const toggle = (key: string) =>
    setOpenSections((prev) => ({ ...prev, [key]: !prev[key] }))

  const updateConfig = (updates: Partial<FeaturesConfig>) => {
    onChange({ ...config, ...updates })
  }

  const updateSandbox = (
    updates: Partial<NonNullable<FeaturesConfig['sandbox']>>,
  ) => {
    updateConfig({ sandbox: { ...config.sandbox, ...updates } })
  }

  const updateSandboxNested = (
    key: 'docker' | 'kubernetes' | 'ssh' | 'portExposure' | 'firecracker',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.sandbox?.[key] as Record<string, unknown> | undefined) ?? {}
    updateSandbox({ [key]: { ...current, ...updates } } as Partial<
      NonNullable<FeaturesConfig['sandbox']>
    >)
  }

  const updateSandboxPortExposureNested = (
    key: 'tls' | 'cors',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.sandbox?.portExposure?.[key] as
        | Record<string, unknown>
        | undefined) ?? {}
    updateSandboxNested('portExposure', { [key]: { ...current, ...updates } })
  }

  const parseInteger = (value: string, fallback: number) => {
    const n = Number.parseInt(value, 10)
    return Number.isFinite(n) ? n : fallback
  }

  const parseCsv = (value: string) => {
    return value
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
  }

  const backend = config.sandbox?.backend ?? 'kubernetes'
  const isCloudManaged = !isSelfHosted
  const maxCpu = config.sandbox?.maxCpu ?? 4
  const maxMemoryMb = config.sandbox?.maxMemoryMb ?? 4096
  const maxDiskMb = config.sandbox?.maxDiskMb ?? 4096
  const maxTimeoutSeconds = config.sandbox?.maxTimeoutSeconds ?? 3600

  const cpuOptions = useMemo(
    () => withCurrentOption([0.25, 0.5, 1, 2, 4, 8, 16], maxCpu),
    [maxCpu],
  )
  const memoryOptions = useMemo(
    () =>
      withCurrentOption(
        [256, 512, 1024, 2048, 4096, 8192, 16384, 32768],
        maxMemoryMb,
      ),
    [maxMemoryMb],
  )
  const diskOptions = useMemo(
    () =>
      withCurrentOption([512, 1024, 2048, 4096, 8192, 16384, 32768], maxDiskMb),
    [maxDiskMb],
  )
  const timeoutOptions = useMemo(
    () =>
      withCurrentOption(
        [60, 120, 300, 600, 1800, 3600, 7200, 21600],
        maxTimeoutSeconds,
      ),
    [maxTimeoutSeconds],
  )

  const sandboxPricing = useMemo(() => resolveSandboxPricing(config), [config])

  const estimatedPricing = useMemo(() => {
    const cpu = Math.max(0, maxCpu)
    const memoryGb = Math.max(0, maxMemoryMb / 1024)
    const diskGb = Math.max(0, maxDiskMb / 1024)

    const cpuHourlyRaw = cpu * sandboxPricing.cpuPerHourUsd
    const memoryHourlyRaw = memoryGb * sandboxPricing.memoryGbPerHourUsd
    const platformHourlyRaw = sandboxPricing.platformFeePerHourUsd
    const subtotalHourlyRaw =
      cpuHourlyRaw + memoryHourlyRaw + diskHourlyRaw + platformHourlyRaw

    const hourly = sandboxPricing.enabled ? subtotalHourlyRaw : 0
    const daily = hourly * 24
    const monthly = daily * 30


    return {
      hourly,
      daily,
      monthly,
      tierHourly,
      breakdown: {
        cpu,
        memoryGb,
        diskGb,
        memoryGiBSecondsPerHour: memoryGb * 3600,
        cpuHourlyRaw,
        memoryHourlyRaw,
        diskHourlyRaw,
        platformHourlyRaw,
        subtotalHourlyRaw,
      },
    }
  }, [maxCpu, maxDiskMb, maxMemoryMb, sandboxPricing])

  const isGiBSecondUnit = billingUnit === 'gib_second'
  const usageUnitLabel = isGiBSecondUnit ? 'GiB-sec/hr' : 'GiB-hr/hr'
  const rateUnitLabel = isGiBSecondUnit ? '/GiB-sec' : '/GiB-hr'
  const rateDecimals = isGiBSecondUnit ? 8 : 4
  const memoryUsageDisplay = isGiBSecondUnit
    ? estimatedPricing.breakdown.memoryGiBSecondsPerHour
    : estimatedPricing.breakdown.memoryGb
  const diskUsageDisplay = isGiBSecondUnit
    ? estimatedPricing.breakdown.diskGb * 3600
    : estimatedPricing.breakdown.diskGb
  const memoryRateDisplay = isGiBSecondUnit
    ? sandboxPricing.memoryGbPerHourUsd / 3600
    : sandboxPricing.memoryGbPerHourUsd

  useEffect(() => {
    // Cloud-managed instances should not run Docker sandboxes.
    if (isCloudManaged && backend === 'docker') {
      updateSandbox({ backend: 'kubernetes' })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isCloudManaged, backend])

}
