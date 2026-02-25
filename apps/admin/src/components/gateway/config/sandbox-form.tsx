import { useState } from 'react'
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

export function SandboxForm({ config, onChange }: SandboxFormProps) {
  const [openSections, setOpenSections] = useState<Record<string, boolean>>({
    general: true,
    backend: true,
    network: false,
    portExposure: false,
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

  const parseFloatValue = (value: string, fallback: number) => {
    const n = Number.parseFloat(value)
    return Number.isFinite(n) ? n : fallback
  }

  const parseCsv = (value: string) => {
    return value
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
  }

  const backend = config.sandbox?.backend ?? 'docker'

  return (
    <div>
      {/* Enable Toggle — always visible */}
      <div className="flex items-center justify-between py-2.5">
        <div>
          <span className="text-sm text-white">Enable Sandbox</span>
          <p className="text-xs text-brand-main-200 mt-0.5">
            Run agent code in isolated sandbox environments
          </p>
        </div>
        <Switch
          checked={config.sandbox?.enabled ?? false}
          onCheckedChange={(checked) => updateSandbox({ enabled: checked })}
        />
      </div>

      {/* ── General ── */}
      <Collapsible open={openSections.general} className="w-full">
        <div className="border-t border-brand-main-600/30">
          <SectionHeader
            title="General"
            description="Backend selection, default image, and resource limits"
            open={!!openSections.general}
            onToggle={() => toggle('general')}
          />
        </div>
        <CollapsibleContent>
          <div className="pb-4 space-y-4">
            <div className="grid grid-cols-2 gap-4">
              <Field label="Backend" hint="Container runtime to use for sandboxes">
                <Select
                  value={backend}
                  onValueChange={(value) => updateSandbox({ backend: value })}
                >
                  <SelectTrigger className="w-full bg-brand-main-700/50 border-brand-main-500 text-white">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="docker">Docker</SelectItem>
                    <SelectItem value="kubernetes">Kubernetes</SelectItem>
                    <SelectItem value="firecracker">Firecracker</SelectItem>
                  </SelectContent>
                </Select>
              </Field>
              <Field label="Default Image" hint="Base container image for new sandboxes">
                <Input
                  value={config.sandbox?.defaultImage ?? ''}
                  onChange={(e) => updateSandbox({ defaultImage: e.target.value })}
                  placeholder="everstack/sandbox:base"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>

            <div className="grid grid-cols-4 gap-4">
              <Field label="Max CPU" hint="vCPU cores">
                <Input
                  type="number"
                  step="0.1"
                  value={config.sandbox?.maxCpu ?? 4}
                  onChange={(e) =>
                    updateSandbox({ maxCpu: parseFloatValue(e.target.value, 4) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Memory" hint="Megabytes">
                <Input
                  type="number"
                  value={config.sandbox?.maxMemoryMb ?? 4096}
                  onChange={(e) =>
                    updateSandbox({ maxMemoryMb: parseInteger(e.target.value, 4096) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Disk" hint="Megabytes">
                <Input
                  type="number"
                  value={config.sandbox?.maxDiskMb ?? 4096}
                  onChange={(e) =>
                    updateSandbox({ maxDiskMb: parseInteger(e.target.value, 4096) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Timeout" hint="Seconds">
                <Input
                  type="number"
                  value={config.sandbox?.maxTimeoutSeconds ?? 3600}
                  onChange={(e) =>
                    updateSandbox({ maxTimeoutSeconds: parseInteger(e.target.value, 3600) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>

            <div className="grid grid-cols-2 gap-4">
              <Field label="Allowed Images" hint="Comma-separated list of allowed container images">
                <Input
                  value={(config.sandbox?.allowedImages ?? []).join(', ')}
                  onChange={(e) =>
                    updateSandbox({ allowedImages: parseCsv(e.target.value) })
                  }
                  placeholder="everstack/sandbox:base, ghcr.io/everstacklabs/runtime:*"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="DNS Servers" hint="Comma-separated DNS resolver addresses">
                <Input
                  value={(config.sandbox?.dnsServers ?? []).join(', ')}
                  onChange={(e) =>
                    updateSandbox({ dnsServers: parseCsv(e.target.value) })
                  }
                  placeholder="1.1.1.1, 8.8.8.8"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>

            <div className="grid grid-cols-2 gap-4">
              <Field label="Keep-Warm Idle" hint="Seconds to keep idle sandboxes warm (0 = disabled)">
                <Input
                  type="number"
                  value={config.sandbox?.defaultKeepWarmIdleSeconds ?? 0}
                  onChange={(e) =>
                    updateSandbox({ defaultKeepWarmIdleSeconds: parseInteger(e.target.value, 0) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Concurrent Creates" hint="0 = unlimited">
                <Input
                  type="number"
                  value={config.sandbox?.maxConcurrentCreates ?? 0}
                  onChange={(e) =>
                    updateSandbox({ maxConcurrentCreates: parseInteger(e.target.value, 0) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>
          </div>
        </CollapsibleContent>
      </Collapsible>

      {/* ── Backend-specific ── */}
      <Collapsible open={openSections.backend} className="w-full">
        <div className="border-t border-brand-main-600/30">
          <SectionHeader
            title={`${backend.charAt(0).toUpperCase() + backend.slice(1)} Backend`}
            description={
              backend === 'docker'
                ? 'Docker daemon connection and image management'
                : backend === 'kubernetes'
                  ? 'Kubernetes namespace, auth, and scheduling'
                  : 'Firecracker microVM paths and pool sizing'
            }
            open={!!openSections.backend}
            onToggle={() => toggle('backend')}
          />
        </div>
        <CollapsibleContent>
          <div className="pb-4 space-y-4">
            {backend === 'docker' && (
              <>
                <Field label="Docker Host" hint="Docker daemon socket or TCP address">
                  <Input
                    value={config.sandbox?.docker?.host ?? ''}
                    onChange={(e) =>
                      updateSandboxNested('docker', { host: e.target.value })
                    }
                    placeholder="unix:///var/run/docker.sock"
                    className="bg-brand-main-700/50 border-brand-main-500 text-white"
                  />
                </Field>
                <div className="grid grid-cols-2 gap-4">
                  <SwitchField
                    label="Auto Pull"
                    hint="Pull images automatically"
                    checked={config.sandbox?.docker?.autoPull ?? true}
                    onCheckedChange={(checked) =>
                      updateSandboxNested('docker', { autoPull: checked })
                    }
                  />
                  <SwitchField
                    label="Auto Build"
                    hint="Build images if missing"
                    checked={config.sandbox?.docker?.autoBuild ?? true}
                    onCheckedChange={(checked) =>
                      updateSandboxNested('docker', { autoBuild: checked })
                    }
                  />
                </div>
              </>
            )}

            {backend === 'kubernetes' && (
              <>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Namespace" hint="Kubernetes namespace for sandbox pods">
                    <Input
                      value={config.sandbox?.kubernetes?.namespace ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('kubernetes', { namespace: e.target.value })
                      }
                      placeholder="everstack-sandboxes"
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Image Pull Policy">
                    <Input
                      value={config.sandbox?.kubernetes?.imagePullPolicy ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('kubernetes', { imagePullPolicy: e.target.value })
                      }
                      placeholder="IfNotPresent"
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Service Account">
                    <Input
                      value={config.sandbox?.kubernetes?.serviceAccount ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('kubernetes', { serviceAccount: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Kubeconfig" hint="Path to kubeconfig file (blank = in-cluster)">
                    <Input
                      value={config.sandbox?.kubernetes?.kubeconfig ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('kubernetes', { kubeconfig: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
                <Field label="Node Selector" hint="key=value pairs, comma-separated">
                  <Input
                    value={Object.entries(config.sandbox?.kubernetes?.nodeSelector ?? {})
                      .map(([k, v]) => `${k}=${v}`)
                      .join(', ')}
                    onChange={(e) => {
                      const entries = parseCsv(e.target.value)
                      const nodeSelector = entries.reduce<Record<string, string>>(
                        (acc, item) => {
                          const [k, ...rest] = item.split('=')
                          if (!k) return acc
                          const key = k.trim()
                          const value = rest.join('=').trim()
                          if (key && value) acc[key] = value
                          return acc
                        },
                        {},
                      )
                      updateSandboxNested('kubernetes', { nodeSelector })
                    }}
                    placeholder="kubernetes.io/os=linux, node-type=general"
                    className="bg-brand-main-700/50 border-brand-main-500 text-white"
                  />
                </Field>
              </>
            )}

            {backend === 'firecracker' && (
              <>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Binary Path" hint="Path to the firecracker binary">
                    <Input
                      value={config.sandbox?.firecracker?.binaryPath ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { binaryPath: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Kernel Path" hint="Path to the guest kernel image">
                    <Input
                      value={config.sandbox?.firecracker?.kernelPath ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { kernelPath: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Rootfs Directory">
                    <Input
                      value={config.sandbox?.firecracker?.rootfsDir ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { rootfsDir: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Work Directory">
                    <Input
                      value={config.sandbox?.firecracker?.workDir ?? ''}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { workDir: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>

                <h5 className="text-xs font-medium text-brand-main-100 pt-2">
                  Pool Configuration
                </h5>
                <div className="grid grid-cols-4 gap-4">
                  <Field label="Min Size">
                    <Input
                      type="number"
                      value={config.sandbox?.firecracker?.poolMinSize ?? 0}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { poolMinSize: parseInteger(e.target.value, 0) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Max Size">
                    <Input
                      type="number"
                      value={config.sandbox?.firecracker?.poolMaxSize ?? 0}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { poolMaxSize: parseInteger(e.target.value, 0) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Max Total">
                    <Input
                      type="number"
                      value={config.sandbox?.firecracker?.poolMaxTotal ?? 0}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { poolMaxTotal: parseInteger(e.target.value, 0) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Replenish Batch">
                    <Input
                      type="number"
                      value={config.sandbox?.firecracker?.replenishBatch ?? 0}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { replenishBatch: parseInteger(e.target.value, 0) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Replenish Interval" hint="Milliseconds">
                    <Input
                      type="number"
                      value={config.sandbox?.firecracker?.replenishIntervalMs ?? 0}
                      onChange={(e) =>
                        updateSandboxNested('firecracker', { replenishIntervalMs: parseInteger(e.target.value, 0) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <SwitchField
                    label="Warmup On Start"
                    hint="Pre-create VMs at startup"
                    checked={config.sandbox?.firecracker?.warmupOnStart ?? false}
                    onCheckedChange={(checked) =>
                      updateSandboxNested('firecracker', { warmupOnStart: checked })
                    }
                  />
                </div>
              </>
            )}
          </div>
        </CollapsibleContent>
      </Collapsible>

      {/* ── SSH ── */}
      <Collapsible open={openSections.network} className="w-full">
        <div className="border-t border-brand-main-600/30">
          <SectionHeader
            title="SSH Access"
            description="SSH connectivity for sandbox instances"
            open={!!openSections.network}
            onToggle={() => toggle('network')}
          />
        </div>
        <CollapsibleContent>
          <div className="pb-4 space-y-4">
            <div className="grid grid-cols-2 gap-4">
              <Field label="Listen Address" hint="Address the SSH server binds to">
                <Input
                  value={config.sandbox?.ssh?.listenAddr ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('ssh', { listenAddr: e.target.value })
                  }
                  placeholder=":2222"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Host" hint="External hostname for SSH connections">
                <Input
                  value={config.sandbox?.ssh?.host ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('ssh', { host: e.target.value })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>
          </div>
        </CollapsibleContent>
      </Collapsible>

      {/* ── Port Exposure ── */}
      <Collapsible open={openSections.portExposure} className="w-full">
        <div className="border-t border-brand-main-600/30">
          <SectionHeader
            title="Port Exposure"
            description="Expose sandbox ports via a reverse proxy with optional TLS and CORS"
            open={!!openSections.portExposure}
            onToggle={() => toggle('portExposure')}
          />
        </div>
        <CollapsibleContent>
          <div className="pb-4 space-y-4">
            {/* Enable + core settings */}
            <SwitchField
              label="Enable Port Exposure"
              hint="Expose sandbox ports externally"
              checked={config.sandbox?.portExposure?.enabled ?? false}
              onCheckedChange={(checked) =>
                updateSandboxNested('portExposure', { enabled: checked })
              }
            />

            <div className="grid grid-cols-3 gap-4">
              <Field label="Base Domain" hint="Wildcard domain for exposed ports">
                <Input
                  value={config.sandbox?.portExposure?.baseDomain ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('portExposure', { baseDomain: e.target.value })
                  }
                  placeholder="*.sandbox.example.com"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Listen Address">
                <Input
                  value={config.sandbox?.portExposure?.listenAddr ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('portExposure', { listenAddr: e.target.value })
                  }
                  placeholder=":8443"
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Ports / Sandbox">
                <Input
                  type="number"
                  value={config.sandbox?.portExposure?.maxPortsPerSandbox ?? 5}
                  onChange={(e) =>
                    updateSandboxNested('portExposure', { maxPortsPerSandbox: parseInteger(e.target.value, 5) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>

            <div className="grid grid-cols-2 gap-4">
              <Field label="Request Timeout" hint="Seconds">
                <Input
                  type="number"
                  value={config.sandbox?.portExposure?.requestTimeoutSeconds ?? 120}
                  onChange={(e) =>
                    updateSandboxNested('portExposure', { requestTimeoutSeconds: parseInteger(e.target.value, 120) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
              <Field label="Max Request Body" hint="Megabytes">
                <Input
                  type="number"
                  value={config.sandbox?.portExposure?.maxRequestBodyMb ?? 50}
                  onChange={(e) =>
                    updateSandboxNested('portExposure', { maxRequestBodyMb: parseInteger(e.target.value, 50) })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </Field>
            </div>

            {/* TLS sub-section */}
            <div className="border-t border-brand-main-600/30 pt-4">
              <h5 className="text-xs font-medium text-brand-main-100 mb-3">TLS</h5>
              <div className="space-y-3">
                <div className="grid grid-cols-2 gap-4">
                  <SwitchField
                    label="TLS Enabled"
                    checked={config.sandbox?.portExposure?.tls?.enabled ?? false}
                    onCheckedChange={(checked) =>
                      updateSandboxPortExposureNested('tls', { enabled: checked })
                    }
                  />
                  <SwitchField
                    label="Autocert"
                    hint="Auto-provision certificates"
                    checked={config.sandbox?.portExposure?.tls?.autocert ?? false}
                    onCheckedChange={(checked) =>
                      updateSandboxPortExposureNested('tls', { autocert: checked })
                    }
                  />
                </div>
                <div className="grid grid-cols-3 gap-4">
                  <Field label="Cert Path">
                    <Input
                      value={config.sandbox?.portExposure?.tls?.certPath ?? ''}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('tls', { certPath: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Key Path">
                    <Input
                      value={config.sandbox?.portExposure?.tls?.keyPath ?? ''}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('tls', { keyPath: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Autocert Directory">
                    <Input
                      value={config.sandbox?.portExposure?.tls?.autocertDir ?? ''}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('tls', { autocertDir: e.target.value })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
              </div>
            </div>

            {/* CORS sub-section */}
            <div className="border-t border-brand-main-600/30 pt-4">
              <h5 className="text-xs font-medium text-brand-main-100 mb-3">CORS</h5>
              <div className="space-y-3">
                <SwitchField
                  label="CORS Enabled"
                  checked={config.sandbox?.portExposure?.cors?.enabled ?? true}
                  onCheckedChange={(checked) =>
                    updateSandboxPortExposureNested('cors', { enabled: checked })
                  }
                />
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Allowed Origins" hint="Comma-separated">
                    <Input
                      value={(config.sandbox?.portExposure?.cors?.allowedOrigins ?? []).join(', ')}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('cors', { allowedOrigins: parseCsv(e.target.value) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Allowed Methods" hint="Comma-separated">
                    <Input
                      value={(config.sandbox?.portExposure?.cors?.allowedMethods ?? []).join(', ')}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('cors', { allowedMethods: parseCsv(e.target.value) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
                <div className="grid grid-cols-2 gap-4">
                  <Field label="Allowed Headers" hint="Comma-separated">
                    <Input
                      value={(config.sandbox?.portExposure?.cors?.allowedHeaders ?? []).join(', ')}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('cors', { allowedHeaders: parseCsv(e.target.value) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                  <Field label="Max Age" hint="Seconds">
                    <Input
                      type="number"
                      value={config.sandbox?.portExposure?.cors?.maxAgeSeconds ?? 3600}
                      onChange={(e) =>
                        updateSandboxPortExposureNested('cors', { maxAgeSeconds: parseInteger(e.target.value, 3600) })
                      }
                      className="bg-brand-main-700/50 border-brand-main-500 text-white"
                    />
                  </Field>
                </div>
              </div>
            </div>
          </div>
        </CollapsibleContent>
      </Collapsible>
    </div>
  )
}
