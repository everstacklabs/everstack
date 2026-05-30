import { useState, useMemo, useEffect, useRef, useCallback } from 'react'
import { X, Upload, Loader2, Paperclip } from 'lucide-react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import {
  useCreateSandbox,
  useSandboxInstance,
  useSandboxTemplates,
} from '@/hooks/deployments/use-sandbox'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import type { CreateSandboxParams, SandboxTemplate } from '@/server/sandbox'
import { ObjectPurpose } from '@/server/storage'
import { EnvironmentCard } from './environment-card'
import {
  useFileUpload,
  getReadableUploadErrorMessage,
} from '@/hooks/storage/use-file-upload'

const {
  Button,
  Input,
  Label,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
} = ui

/** TTL option: value is seconds sent to the API. -1 = no expiration. */
interface TtlOption {
  value: string // string for Select component
  label: string
  seconds: number // actual value: -1 = no expiration, >0 = seconds
}

/** Returns available TTL options based on the user's plan tier. */
function getTtlOptionsForTier(tier: string): TtlOption[] {
}

// Fallback templates used when the API is unavailable (e.g. backend not yet rebuilt).
// Mirrors the server-side TemplateCatalog in internal/sandbox/templates.go.
const FALLBACK_TEMPLATES: SandboxTemplate[] = [
  {
    id: 'tpl_node',
    name: 'Node.js',
    slug: 'node',
    description: 'JavaScript/TypeScript runtime',
    icon: 'simple-icons:nodedotjs',
    iconColor: '#5FA04E',
    image: 'node:24-slim',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/trooper',
  },
  {
    id: 'tpl_deno',
    name: 'Deno',
    slug: 'deno',
    description: 'Secure TypeScript runtime',
    icon: 'simple-icons:deno',
    iconColor: '#70FFAF',
    image: 'denoland/deno:latest',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/trooper',
  },
  {
    id: 'tpl_python',
    name: 'Python',
    slug: 'python',
    description: 'Python 3 with pip',
    icon: 'simple-icons:python',
    iconColor: '#3776AB',
    image: 'python:3.12-slim',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/trooper',
  },
  {
    id: 'tpl_rust',
    name: 'Rust',
    slug: 'rust',
    description: 'Rust with cargo',
    icon: 'simple-icons:rust',
    iconColor: '#DEA584',
    image: 'rust:1-slim',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'allow',
    workDir: '/trooper',
  },
  {
    id: 'tpl_go',
    name: 'Go',
    slug: 'go',
    description: 'Go with modules',
    icon: 'simple-icons:go',
    iconColor: '#00ADD8',
    image: 'golang:1.23-bookworm',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'allow',
    workDir: '/trooper',
  },
  {
    id: 'tpl_ubuntu',
    name: 'Ubuntu',
    slug: 'ubuntu',
    description: 'General-purpose Linux',
    icon: 'simple-icons:ubuntu',
    iconColor: '#E95420',
    image: 'ubuntu:24.04',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/trooper',
  },
]

// Custom option appended to API templates
const CUSTOM_OPTION = {
  id: 'custom',
  name: 'Custom',
  slug: 'custom',
  description: 'Use any Docker image',
  icon: 'heroicons:cube-transparent',
  iconColor: '#a78bfa',
  image: '',
} as const

interface MachineProfile {
  id: string
  label: string
  cpu: number
  memoryMb: number
  diskMb: number
}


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

function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min
  return Math.max(min, Math.min(max, value))
}

export function CreateSandboxPage({
  recreateFromSandboxId,
}: { recreateFromSandboxId?: string } = {}) {
  const navigate = useNavigate()
  const createMutation = useCreateSandbox()
  const { data: apiTemplates } = useSandboxTemplates()
  const { data: featuresSection } = useRuntimeConfigSection('features')
  // When recreating, pull the source sandbox so we can pre-fill the form.
  // Sandboxes have no in-place update RPC, so editing means "create new
  // with these tweaks" — the user can terminate the source from the
  // sandboxes list once the new one is healthy.
  const { data: sourceSandbox } = useSandboxInstance(recreateFromSandboxId)
  const isRecreate = !!recreateFromSandboxId
  const sourceConfig = (sourceSandbox?.config ?? {}) as Record<string, unknown>
  const sourceNum = (key: string): number | undefined => {
    const v = sourceConfig[key]
    return typeof v === 'number' ? v : undefined
  }
  const sourceStr = (key: string): string | undefined => {
    const v = sourceConfig[key]
    return typeof v === 'string' ? v : undefined
  }
  const sourceStrArray = (key: string): string[] | undefined => {
    const v = sourceConfig[key]
    return Array.isArray(v) && v.every((x) => typeof x === 'string')
      ? (v as string[])
      : undefined
  }

  // Use API templates when available, fall back to hardcoded list
  const templates =
    apiTemplates && apiTemplates.length > 0 ? apiTemplates : FALLBACK_TEMPLATES

  const [step, setStep] = useState<1 | 2>(1)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [customImage, setCustomImage] = useState('')

  const [sandboxName, setSandboxName] = useState('')
  const [cpuLimit, setCpuLimit] = useState(1)
  const [memoryMb, setMemoryMb] = useState(512)
  const [diskMb, setDiskMb] = useState(20480) // 20 GiB dedicated storage, included free
  const [timeoutSeconds, setTimeoutSeconds] = useState(300)
  const [networkMode, setNetworkMode] = useState('allow')
  const [allowedHosts, setAllowedHosts] = useState<string[]>([])
  const [hostInput, setHostInput] = useState('')
  const [sshEnabled, setSshEnabled] = useState(false)
  const [labels, setLabels] = useState<Array<{ key: string; value: string }>>([])
  const [labelKeyInput, setLabelKeyInput] = useState('')
  const [labelValueInput, setLabelValueInput] = useState('')

  // File upload for sandbox
  const fileInputRef = useRef<HTMLInputElement>(null)
  const { upload: uploadFile } = useFileUpload()
  const [uploadedFiles, setUploadedFiles] = useState<
    Array<{ name: string; objectId?: string; uploading?: boolean }>
  >([])

  const handleFilesSelected = useCallback(
    async (e: React.ChangeEvent<HTMLInputElement>) => {
      const files = e.target.files
      if (!files?.length) return
      for (const file of Array.from(files)) {
        const entry = { name: file.name, uploading: true }
        setUploadedFiles((prev) => [...prev, entry])
        try {
          const result = await uploadFile(file, ObjectPurpose.UPLOAD, 'sandbox')
          setUploadedFiles((prev) =>
            prev.map((f) =>
              f === entry
                ? { ...f, objectId: result.objectId, uploading: false }
                : f,
            ),
          )
        } catch (err) {
          setUploadedFiles((prev) => prev.filter((f) => f !== entry))
          const msg = getReadableUploadErrorMessage(err)
          toast.error(`Failed to upload ${file.name}: ${msg}`)
          console.error('Sandbox file upload error:', err)
        }
      }
      if (fileInputRef.current) fileInputRef.current.value = ''
    },
    [uploadFile],
  )

  const ttlOptions = useMemo(() => getTtlOptionsForTier(tier), [tier])
  const [selectedTtl, setSelectedTtl] = useState<string>(
    ttlOptions[0]?.value ?? '1d',
  )

  useEffect(() => {
    setSelectedTtl(ttlOptions[0]?.value ?? '1d')
  }, [ttlOptions])

  const isCustom = selectedId === 'custom'
  const selectedTemplate = templates.find(
    (t) => t.id === selectedId || t.slug === selectedId,
  )

  // Pre-fill resource fields when a template is selected
  useEffect(() => {
    if (selectedTemplate) {
      setCpuLimit(selectedTemplate.cpuLimit || 1)
      setMemoryMb(selectedTemplate.memoryMb || 512)
      setDiskMb(selectedTemplate.diskMb || 1024)
      setTimeoutSeconds(selectedTemplate.timeoutSeconds || 300)
      setNetworkMode(selectedTemplate.networkMode || 'deny')
    }
  }, [selectedTemplate])

  // Pre-fill from a source sandbox when recreating. Runs once the source
  // record arrives. The image-on-config can land under "image" (the column
  // is normalized) or inside the JSONB config map for older rows — try
  // both. Jumps straight to step 2 (the resource form) since the user is
  // editing, not picking a template.
  const recreatePrefillRef = useRef(false)
  useEffect(() => {
    if (!isRecreate || !sourceSandbox || recreatePrefillRef.current) return
    recreatePrefillRef.current = true

    const img = sourceSandbox.image || sourceStr('image') || ''
    if (img) {
      setSelectedId('custom')
      setCustomImage(img)
    }
    if (sourceSandbox.name) {
      setSandboxName(sourceSandbox.name + ' (edited)')
    }
    const cpu = sourceNum('cpu_limit') ?? sourceNum('cpuLimit')
    if (cpu && cpu > 0) setCpuLimit(cpu)
    const mem = sourceNum('memory_mb') ?? sourceNum('memoryMb')
    if (mem && mem > 0) setMemoryMb(mem)
    const disk = sourceNum('disk_mb') ?? sourceNum('diskMb')
    if (disk && disk > 0) setDiskMb(disk)
    const timeout = sourceNum('timeout_seconds') ?? sourceNum('timeoutSeconds')
    if (timeout && timeout > 0) setTimeoutSeconds(timeout)
    const nm = sourceStr('network_mode') ?? sourceStr('networkMode')
    if (nm) setNetworkMode(nm)
    const hosts =
      sourceStrArray('allowed_hosts') ?? sourceStrArray('allowedHosts')
    if (hosts && hosts.length > 0) setAllowedHosts(hosts)
    if (sourceSandbox.sshEnabled != null) setSshEnabled(!!sourceSandbox.sshEnabled)

    setStep(2)
  }, [isRecreate, sourceSandbox])

  const selectedMachineProfile = useMemo(() => {
    const found = MACHINE_PROFILES.find(
      (profile) =>
        profile.cpu === cpuLimit &&
        profile.memoryMb === memoryMb &&
        profile.diskMb === diskMb,
    )
    return found?.id ?? 'custom'
  }, [cpuLimit, memoryMb, diskMb])

  const hoursPerDay = useMemo(() => {
    const ttlOption = ttlOptions.find((o) => o.value === selectedTtl)
    if (!ttlOption) return 8
    if (ttlOption.seconds === -1) return 24
    return Math.min(24, Math.max(1, Math.ceil(ttlOption.seconds / 3600)))
  }, [selectedTtl, ttlOptions])



  const resolvedImage = isCustom ? customImage : (selectedTemplate?.image ?? '')

  const canContinue =
    selectedId !== null && (!isCustom || customImage.trim().length > 0)

  // Resolve icon/name for header display
  const selectedIcon = isCustom ? CUSTOM_OPTION.icon : selectedTemplate?.icon
  const selectedIconColor = isCustom
    ? CUSTOM_OPTION.iconColor
    : selectedTemplate?.iconColor
  const selectedName = isCustom ? 'Custom' : selectedTemplate?.name

  const handleCreate = () => {
    const ttlOption = ttlOptions.find((o) => o.value === selectedTtl)
    // When API templates are available, send templateId so the server resolves config.
    // When using fallback templates, send the image directly.
    const useTemplateId = !isCustom && apiTemplates && apiTemplates.length > 0
    const params: CreateSandboxParams = {
      templateId: useTemplateId ? (selectedId ?? undefined) : undefined,
      image: isCustom ? customImage : selectedTemplate?.image,
      cpuLimit: cpuLimit,
      memoryMb: memoryMb,
      diskMb: diskMb,
      timeoutSeconds: timeoutSeconds,
      networkMode: networkMode,
      allowedHosts:
        networkMode === 'whitelist' && allowedHosts.length > 0
          ? allowedHosts
          : undefined,
      idleRetentionSeconds: ttlOption?.seconds,
      name: sandboxName.trim() || undefined,
      sshEnabled: sshEnabled || undefined,
      labels: labels.length > 0
        ? Object.fromEntries(labels.filter(l => l.key.trim()).map(l => [l.key.trim(), l.value]))
        : undefined,
    }
    toast.info(`Creating sandbox with ${resolvedImage}...`)
    createMutation.mutate(params, {
      onSuccess: () => toast.success('Sandbox created successfully'),
      onError: () => toast.error('Failed to create sandbox'),
    })
    // Navigate immediately — the placeholder row is already in the cache via
    // onMutate, so the user sees the new sandbox land instantly instead of
    // staring at a "Creating..." spinner while the backend pulls the image
    // and starts the container.
    navigate({ to: '/deployments/sandboxes', search: { tab: 'instances' } })
  }

}
