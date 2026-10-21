import { useState, useMemo, useEffect, useRef } from 'react'
import { X } from 'lucide-react'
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
import {
  useGitHubInstallations,
  useGitHubRepositories,
  useGitHubBranches,
} from '@/hooks/integrations/use-github'
import type {
  CreateSandboxParams,
  SandboxStorageMount,
  SandboxTemplate,
} from '@/server/sandbox'
import { EnvironmentCard } from './environment-card'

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
    image: 'ghcr.io/everstacklabs/sandbox:node',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/workspace',
  },
  {
    id: 'tpl_deno',
    name: 'Deno',
    slug: 'deno',
    description: 'Secure TypeScript runtime',
    icon: 'simple-icons:deno',
    iconColor: '#70FFAF',
    image: 'ghcr.io/everstacklabs/sandbox:deno',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/workspace',
  },
  {
    id: 'tpl_python',
    name: 'Python',
    slug: 'python',
    description: 'Python 3 with pip',
    icon: 'simple-icons:python',
    iconColor: '#3776AB',
    image: 'ghcr.io/everstacklabs/sandbox:python',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/workspace',
  },
  {
    id: 'tpl_rust',
    name: 'Rust',
    slug: 'rust',
    description: 'Rust with cargo',
    icon: 'simple-icons:rust',
    iconColor: '#DEA584',
    image: 'ghcr.io/everstacklabs/sandbox:rust',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'allow',
    workDir: '/workspace',
  },
  {
    id: 'tpl_go',
    name: 'Go',
    slug: 'go',
    description: 'Go with modules',
    icon: 'simple-icons:go',
    iconColor: '#00ADD8',
    image: 'ghcr.io/everstacklabs/sandbox:go',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'allow',
    workDir: '/workspace',
  },
  {
    id: 'tpl_ubuntu',
    name: 'Ubuntu',
    slug: 'ubuntu',
    description: 'General-purpose Linux with Node.js and Python',
    icon: 'simple-icons:ubuntu',
    iconColor: '#E95420',
    image: 'ghcr.io/everstacklabs/sandbox:fullstack',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'allow',
    workDir: '/workspace',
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

const DEFAULT_MACHINE_PROFILE = SANDBOX_MACHINE_PROFILES[0]!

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

/** Parse an owner/repo or https://github.com/owner/repo string. */
function parseGitHubRepo(
  value: string,
): { owner: string; repo: string; fullName: string } | null {
  const raw = value.trim()
  if (!raw) return null
  let normalized = raw
  const githubPrefix = 'https://github.com/'
  if (normalized.startsWith(githubPrefix)) {
    normalized = normalized.slice(githubPrefix.length)
  }
  normalized = normalized.replace(/\.git$/, '').replace(/^\/+|\/+$/g, '')
  const parts = normalized.split('/')
  if (parts.length < 2) return null
  const owner = parts[0]
  const repo = parts[1]
  if (!owner || !repo) return null
  return { owner, repo, fullName: `${owner}/${repo}` }
}

/** A single CIDR is a rough IPv4/prefix shape check; backend re-validates. */
function isLikelyCidr(value: string): boolean {
  return /^(\d{1,3}\.){3}\d{1,3}\/\d{1,2}$/.test(value.trim())
}

const STORAGE_MOUNT_TYPES = [
  { value: 's3', label: 'Amazon S3' },
  { value: 'r2', label: 'Cloudflare R2' },
  { value: 'gcs', label: 'Google Cloud Storage' },
  { value: 'azure', label: 'Azure Blob' },
] as const

/** Empty storage-mount draft used when the user adds a new mount row. */
function emptyMount(): SandboxStorageMount {
  return {
    type: 's3',
    bucket: '',
    mountPath: '',
    endpoint: '',
    subpath: '',
    readOnly: false,
  }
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
  const sourceBool = (key: string): boolean | undefined => {
    const v = sourceConfig[key]
    return typeof v === 'boolean' ? v : undefined
  }
  const managedCloud = useMemo(() => isCloudManaged(), [])
  const availableMachineProfiles = useMemo(
    () =>
      managedCloud
        ? sandboxMachineProfilesForTier(tier)
        : SANDBOX_MACHINE_PROFILES,
    [managedCloud, tier],
  )

  // Use API templates when available, fall back to hardcoded list
  const templates =
    apiTemplates && apiTemplates.length > 0 ? apiTemplates : FALLBACK_TEMPLATES

  const [step, setStep] = useState<1 | 2>(1)
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [customImage, setCustomImage] = useState('')

  const [sandboxName, setSandboxName] = useState('')
  const [cpuLimit, setCpuLimit] = useState(DEFAULT_MACHINE_PROFILE.cpu)
  const [memoryMb, setMemoryMb] = useState(DEFAULT_MACHINE_PROFILE.memoryMb)
  const [diskMb, setDiskMb] = useState(DEFAULT_MACHINE_PROFILE.diskMb)
  const [timeoutSeconds, setTimeoutSeconds] = useState(300)
  const [networkMode, setNetworkMode] = useState('allow')
  const [allowedHosts, setAllowedHosts] = useState<string[]>([])
  const [hostInput, setHostInput] = useState('')
  const [sshEnabled, setSshEnabled] = useState(false)
  const [labels, setLabels] = useState<Array<{ key: string; value: string }>>(
    [],
  )
  const [labelKeyInput, setLabelKeyInput] = useState('')
  const [labelValueInput, setLabelValueInput] = useState('')

  // Block-all egress + CIDR allowlist (orthogonal to networkMode). The
  // backend accepts network_allow_cidrs only when network_block_all=true and
  // caps the list at 10 entries.
  const [networkBlockAll, setNetworkBlockAll] = useState(false)
  const [allowCidrs, setAllowCidrs] = useState<string[]>([])
  const [cidrInput, setCidrInput] = useState('')

  // Computer use (desktop/browser automation) + Tailscale tailnet join.
  const [computerUse, setComputerUse] = useState(false)
  const [tailscaleAuthKey, setTailscaleAuthKey] = useState('')

  // Object-storage mounts (S3/R2/GCS/Azure).
  const [mounts, setMounts] = useState<SandboxStorageMount[]>([])

  // Git import (installation → repo → branch).
  const [gitInstallationId, setGitInstallationId] = useState('')
  const [gitRepoUrl, setGitRepoUrl] = useState('')
  const [gitBranch, setGitBranch] = useState('')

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
      // Managed compute has a separate fixed-size selector. Templates choose
      // the software image and defaults, never an unpriced resource tuple.
      if (!managedCloud) {
        setCpuLimit(selectedTemplate.cpuLimit || 1)
        setMemoryMb(selectedTemplate.memoryMb || 512)
        setDiskMb(selectedTemplate.diskMb || 1024)
      }
      setTimeoutSeconds(selectedTemplate.timeoutSeconds || 300)
      setNetworkMode(selectedTemplate.networkMode || 'deny')
    }
  }, [managedCloud, selectedTemplate])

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
    if (sourceSandbox.sshEnabled != null)
      setSshEnabled(!!sourceSandbox.sshEnabled)

    const blockAll =
      sourceBool('network_block_all') ?? sourceBool('networkBlockAll')
    if (blockAll != null) setNetworkBlockAll(blockAll)
    const cidrs =
      sourceStrArray('network_allow_cidrs') ??
      sourceStrArray('networkAllowCidrs')
    if (cidrs && cidrs.length > 0) setAllowCidrs(cidrs)
    const compUse = sourceBool('computer_use') ?? sourceBool('computerUse')
    if (compUse != null) setComputerUse(compUse)
    const repoUrl = sourceStr('git_repo_url') ?? sourceStr('gitRepoUrl')
    if (repoUrl) setGitRepoUrl(repoUrl)
    const branch = sourceStr('git_branch') ?? sourceStr('gitBranch')
    if (branch) setGitBranch(branch)
    const installId =
      sourceNum('git_installation_id') ?? sourceNum('gitInstallationId')
    if (installId && installId > 0) setGitInstallationId(String(installId))

    setStep(2)
  }, [isRecreate, sourceSandbox])

  const selectedMachineProfile = useMemo(() => {
    const found = SANDBOX_MACHINE_PROFILES.find(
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

  // ─── GitHub source pickers ─────────────────────────────────────────
  const { data: gitHubInstallations = [], isLoading: installationsLoading } =
    useGitHubInstallations()
  const selectedInstallationId = Number(gitInstallationId)
  const parsedRepo = useMemo(() => parseGitHubRepo(gitRepoUrl), [gitRepoUrl])
  const repoQueryOptions = useMemo(() => ({ page: 1, perPage: 50 }), [])
  const { data: gitHubReposData, isLoading: reposLoading } =
    useGitHubRepositories(
      Number.isFinite(selectedInstallationId) ? selectedInstallationId : 0,
      repoQueryOptions,
    )
  const branchOptions = useMemo(() => ({ page: 1, perPage: 100 }), [])
  const { data: gitHubBranches = [], isLoading: branchesLoading } =
    useGitHubBranches(
      Number.isFinite(selectedInstallationId) ? selectedInstallationId : 0,
      parsedRepo?.owner ?? '',
      parsedRepo?.repo ?? '',
      branchOptions,
    )
  const gitHubRepos = gitHubReposData?.repositories ?? []
  const selectedRepoInList = useMemo(
    () =>
      !!parsedRepo &&
      gitHubRepos.some((repo) => repo.fullName === parsedRepo.fullName),
    [gitHubRepos, parsedRepo],
  )

  // A mount only ships if it has both a bucket and an absolute mount path.
  const validMounts = useMemo(
    () =>
      mounts.filter(
        (m) => m.bucket.trim().length > 0 && m.mountPath.trim().length > 0,
      ),
    [mounts],
  )

  const updateMount = (index: number, patch: Partial<SandboxStorageMount>) => {
    setMounts((prev) =>
      prev.map((m, i) => (i === index ? { ...m, ...patch } : m)),
    )
  }

  // Resolve icon/name for header display
  const selectedIcon = isCustom ? CUSTOM_OPTION.icon : selectedTemplate?.icon
  const selectedIconColor = isCustom
    ? CUSTOM_OPTION.iconColor
    : selectedTemplate?.iconColor
  const selectedName = isCustom ? 'Custom' : selectedTemplate?.name

  const handleCreate = () => {
    if (managedCloud && selectedMachineProfile === 'custom') {
      toast.error('Choose one of the supported fixed sandbox sizes')
      return
    }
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
      labels:
        labels.length > 0
          ? Object.fromEntries(
              labels
                .filter((l) => l.key.trim())
                .map((l) => [l.key.trim(), l.value]),
            )
          : undefined,
      networkBlockAll: networkBlockAll || undefined,
      networkAllowCidrs:
        networkBlockAll && allowCidrs.length > 0 ? allowCidrs : undefined,
      computerUse: computerUse || undefined,
      tailscaleAuthKey: tailscaleAuthKey.trim() || undefined,
      mounts:
        validMounts.length > 0
          ? validMounts.map((m) => ({
              type: m.type,
              bucket: m.bucket.trim(),
              mountPath: m.mountPath.trim(),
              endpoint: m.endpoint?.trim() || undefined,
              subpath: m.subpath?.trim() || undefined,
              readOnly: m.readOnly || undefined,
            }))
          : undefined,
      gitRepoUrl: gitRepoUrl.trim() || undefined,
      gitBranch: gitBranch.trim() || undefined,
      gitInstallationId:
        selectedInstallationId > 0 ? selectedInstallationId : undefined,
    }
    toast.info(`Creating sandbox with ${resolvedImage}...`)
    createMutation.mutate(params, {
      onSuccess: () => {
        toast.success('Sandbox created successfully')
        navigate({ to: '/deployments/sandboxes', search: { tab: 'instances' } })
      },
      onError: (error) => {
        toast.error(
          error instanceof Error ? error.message : 'Failed to create sandbox',
        )
      },
    })
  }

}
