import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { useState, useMemo, useCallback, useEffect } from 'react'
import { createFileRoute, Link } from '@tanstack/react-router'
import { Trash2, Sparkles, ArrowUp } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast, Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { create } from '@everstack/client'
import { formatTimestamp } from '@everstack/utils/functions/index'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { useFunctions } from '@/hooks/deployments/use-functions'
import {
  useGitHubInstallations,
  useGitHubRepositories,
  useGitHubBranches,
} from '@/hooks/integrations/use-github'
import {
  useTrooper,
  useUpdateTrooper,
  useProvisionTrooper,
  useSleepTrooper,
  useWakeTrooper,
  useDeleteTrooper,
  useTrooperLinks,
  useCreateTrooperLink,
  useDeleteTrooperLink,
  useTrooperSession,
} from '@/hooks/deployments/use-troopers'
import { useSession_ } from '@/hooks/deployments/use-agents'
import { SessionTimeline } from '@/components/deployments/agents/session-timeline'
import {
  SessionStatus,
  AgentSessionSchema,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'

const {
  Input,
  Label,
  Textarea,
  Switch,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
  SelectGroup,
  SelectLabel,
  Tabs,
  TabsContent,
  TabsList,
  TabsTrigger,
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
} = ui

const brandSelectTriggerClass =
  'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const brandSelectContentClass =
  'bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const brandInputClass = 'bg-brand-main-900 border-brand-main-600'
const brandTextareaClass =
  'bg-brand-main-900 border-brand-main-600 focus-visible:border-brand-secondary-500 focus-visible:ring-brand-secondary-500 focus-visible:ring-[1px]'


const TROOPER_VM_IMAGE = 'ubuntu:22.04'

function formatCurrency(amount: number, currency = 'USD'): string {
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency,
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  }).format(amount)
}

function parseGitHubRepo(
  value: string,
): { owner: string; repo: string; fullName: string } | null {
  const raw = value.trim()
  if (!raw) return null
  let normalized = raw
  const githubPrefix = 'https://github.com/'
  if (normalized.startsWith(githubPrefix))
    normalized = normalized.slice(githubPrefix.length)
  normalized = normalized.replace(/\.git$/, '').replace(/^\/+|\/+$/g, '')
  const parts = normalized.split('/')
  if (parts.length < 2) return null
  const owner = parts[0]
  const repo = parts[1]
  if (!owner || !repo) return null
  return { owner, repo, fullName: `${owner}/${repo}` }
}

const STATUS_STYLES: Record<string, string> = {
  created:
    'bg-gray-500/20 text-gray-300 light:text-gray-700 border-gray-500/30',
  provisioning:
    'bg-info-surface-strong text-info border-info-border',
  running:
    'bg-success-surface-strong text-success border-success-border',
  sleeping:
    'bg-warning-surface-strong text-warning border-warning-border',
  waking: 'bg-info-surface-strong text-info border-info-border',
  failed: 'bg-danger-surface-strong text-danger border-danger-border',
  terminated: 'bg-danger-surface-strong text-danger border-danger-border',
}

function formatTrooperStatus(status: string): string {
  if (status === 'sleeping') return 'Idle'
  return status.charAt(0).toUpperCase() + status.slice(1)
}

export const Route = createFileRoute('/deployments/troopers/$trooperId')({
  component: TrooperDetailPage,
})

function TrooperDetailPage() {
  const { trooperId } = Route.useParams()
  const { data: trooper, isLoading, error } = useTrooper(trooperId)
  const deleteMutation = useDeleteTrooper()
  const provisionMutation = useProvisionTrooper()
  const sleepMutation = useSleepTrooper()
  const wakeMutation = useWakeTrooper()
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)
  const [activeTab, setActiveTab] = useState('session')

  if (isLoading) {
    return (
      <div className="flex-1 flex items-center justify-center text-white/70 light:text-black/70">
        <Loader loaderText="Loading instance..." />
      </div>
    )
  }

  if (error || !trooper) {
    return (
      <div className="flex-1 flex flex-col items-center justify-center gap-4">
        <div className="text-danger">
          {error?.message ?? 'Instance not found'}
        </div>
        <Link
          to="/deployments/troopers"
          className="text-sm text-brand-secondary-400 hover:text-brand-secondary-300"
        >
          Back to instances
        </Link>
      </div>
    )
  }

  const isCreated = trooper.status === 'created'
  const isRunning = trooper.status === 'running'
  const isSleeping = trooper.status === 'sleeping'

  const isSessionTab = activeTab === 'session'

}

// ─── Overview Helpers ────────────────────────────────────────────────

function ConfigField({
  label,
  value,
  mono,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="space-y-0.5">
      <div className="text-[11px] text-white/45 light:text-black/45 uppercase tracking-wider">
        {label}
      </div>
      <div className={`text-sm text-brand-main-100 ${mono ? 'font-mono' : ''}`}>
        {value}
      </div>
    </div>
  )
}

function IdentityPreview({
  label,
  content,
}: {
  label: string
  content: string
}) {
  return (
    <div className="rounded-md bg-brand-main-800/50 p-3">
      <div className="text-[10px] text-white/40 light:text-black/40 font-medium mb-1">
        {label}
      </div>
      <div className="text-xs text-brand-main-200 whitespace-pre-wrap line-clamp-4 font-mono">
        {content}
      </div>
    </div>
  )
}

// ─── Identity Tab ────────────────────────────────────────────────────

function IdentityTab({
  trooperId,
  trooper,
}: {
  trooperId: string
  trooper: {
    identity: {
      soulMd: string
      identityMd: string
      userMd: string
      roleMd: string
    }
  }
}) {
  const updateMutation = useUpdateTrooper()
  const [soulMd, setSoulMd] = useState(trooper.identity?.soulMd ?? '')
  const [identityMd, setIdentityMd] = useState(
    trooper.identity?.identityMd ?? '',
  )
  const [userMd, setUserMd] = useState(trooper.identity?.userMd ?? '')
  const [roleMd, setRoleMd] = useState(trooper.identity?.roleMd ?? '')

  function handleSave() {
    updateMutation.mutate(
      { id: trooperId, identity: { soulMd, identityMd, userMd, roleMd } },
      {
        onSuccess: () => toast.success('Identity files updated'),
        onError: (e) => toast.error(`Failed: ${e.message}`),
      },
    )
  }

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Label htmlFor="edit-soul">SOUL.md</Label>
        <Textarea
          id="edit-soul"
          value={soulMd}
          onChange={(e) => setSoulMd(e.target.value)}
          placeholder="Core personality and values..."
          className={`${brandTextareaClass} h-32 font-mono text-xs`}
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="edit-identity">IDENTITY.md</Label>
        <Textarea
          id="edit-identity"
          value={identityMd}
          onChange={(e) => setIdentityMd(e.target.value)}
          placeholder="Who this agent is..."
          className={`${brandTextareaClass} h-32 font-mono text-xs`}
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="edit-user">USER.md</Label>
        <Textarea
          id="edit-user"
          value={userMd}
          onChange={(e) => setUserMd(e.target.value)}
          placeholder="User preferences and context..."
          className={`${brandTextareaClass} h-32 font-mono text-xs`}
        />
      </div>
      <div className="space-y-2">
        <Label htmlFor="edit-role">ROLE.md</Label>
        <Textarea
          id="edit-role"
          value={roleMd}
          onChange={(e) => setRoleMd(e.target.value)}
          placeholder="Role-specific instructions..."
          className={`${brandTextareaClass} h-32 font-mono text-xs`}
        />
      </div>
      <div className="flex justify-end">
        <Button onClick={handleSave} disabled={updateMutation.isPending}>
          {updateMutation.isPending ? 'Saving...' : 'Save Identity'}
        </Button>
      </div>
    </div>
  )
}

// ─── Agent Tab ───────────────────────────────────────────────────────

function AgentTab({
  trooper,
}: {
  trooper: {
    id: string
    model: string
    systemPrompt: string
    tools: string[]
    maxTurns: number
    maxToolCallsPerTurn: number
  }
}) {
  const updateMutation = useUpdateTrooper()
  const { data: gatewayModels = [], isLoading: modelsLoading } =
    useGatewayModels()
  const { data: functions = [] } = useFunctions()
  const [model, setModel] = useState(trooper.model)
  const [systemPrompt, setSystemPrompt] = useState(trooper.systemPrompt ?? '')
  const [selectedTools, setSelectedTools] = useState<string[]>(
    trooper.tools ?? [],
  )
  const [maxTurns, setMaxTurns] = useState(trooper.maxTurns)
  const [maxToolCallsPerTurn, setMaxToolCallsPerTurn] = useState(
    trooper.maxToolCallsPerTurn,
  )

  const toggleTool = (toolName: string) => {
    setSelectedTools((prev) =>
      prev.includes(toolName)
        ? prev.filter((t) => t !== toolName)
        : [...prev, toolName],
    )
  }

  function handleSave() {
    updateMutation.mutate(
      {
        id: trooper.id,
        model,
        systemPrompt,
        tools: selectedTools,
        maxTurns,
        maxToolCallsPerTurn,
      },
      {
        onSuccess: () => toast.success('Agent config updated'),
        onError: (e) => toast.error(`Failed: ${e.message}`),
      },
    )
  }

}

// ─── Sandbox Tab ─────────────────────────────────────────────────────

function SandboxTab({
  trooper,
}: {
  trooper: {
    id: string
    sandbox?: {
      image: string
      cpuLimit: number
      memoryMb: number
      diskMb: number
      networkMode: string
      sshEnabled: boolean
      gitRepoUrl: string
      gitBranch: string
    }
  }
}) {
  const updateMutation = useUpdateTrooper()
  const sb = trooper.sandbox
  const [cpuLimit, setCpuLimit] = useState(sb?.cpuLimit ?? 1.0)
  const [memoryMb, setMemoryMb] = useState(sb?.memoryMb ?? 512)
  const [diskMb, setDiskMb] = useState(sb?.diskMb ?? 2048)
  const [networkMode, setNetworkMode] = useState(sb?.networkMode ?? 'allow')
  const [sshEnabled, setSshEnabled] = useState(sb?.sshEnabled ?? false)
  const [gitRepoUrl, setGitRepoUrl] = useState(sb?.gitRepoUrl ?? '')
  const [gitBranch, setGitBranch] = useState(sb?.gitBranch ?? '')
  const [gitInstallationId, setGitInstallationId] = useState('')

  const {
    data: gitHubInstallations = [],
    isLoading: gitHubInstallationsLoading,
  } = useGitHubInstallations()
  const selectedGitInstallationId = Number(gitInstallationId)
  const parsedRepo = useMemo(() => parseGitHubRepo(gitRepoUrl), [gitRepoUrl])
  const { data: gitHubReposData, isLoading: gitHubReposLoading } =
    useGitHubRepositories(
      Number.isFinite(selectedGitInstallationId)
        ? selectedGitInstallationId
        : 0,
      { page: 1, perPage: 50 },
    )
  const { data: gitHubBranches = [], isLoading: gitHubBranchesLoading } =
    useGitHubBranches(
      Number.isFinite(selectedGitInstallationId)
        ? selectedGitInstallationId
        : 0,
      parsedRepo?.owner ?? '',
      parsedRepo?.repo ?? '',
      { page: 1, perPage: 100 },
    )
  const gitHubRepos = gitHubReposData?.repositories ?? []
  const selectedRepoIsInList = useMemo(
    () =>
      !!parsedRepo &&
      gitHubRepos.some((repo) => repo.fullName === parsedRepo.fullName),
    [gitHubRepos, parsedRepo],
  )

  const estimatedPricing = useMemo(() => {
    const memoryGb = memoryMb / 1024
    const diskGb = diskMb / 1024
    const daily = hourly * 24
    const monthly = daily * 30
    return { hourly, daily, monthly }
  }, [cpuLimit, memoryMb, diskMb])

  function handleSave() {
    updateMutation.mutate(
      {
        id: trooper.id,
        sandbox: {
          image: TROOPER_VM_IMAGE,
          cpuLimit,
          memoryMb,
          diskMb,
          networkMode,
          sshEnabled,
          gitRepoUrl: gitRepoUrl.trim() || undefined,
          gitBranch: gitBranch.trim() || undefined,
        } as any,
      },
      {
        onSuccess: () => toast.success('Sandbox config updated'),
        onError: (e) => toast.error(`Failed: ${e.message}`),
      },
    )
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center gap-2 rounded-md bg-brand-main-900/40 border border-brand-main-700/60 px-3 py-2">
        <span className="text-[11px] text-white/45 light:text-black/45 uppercase tracking-wider">
          Sandbox Image
        </span>
        <span className="text-xs text-zinc-300 light:text-zinc-700 font-mono">
          {TROOPER_VM_IMAGE}
        </span>
      </div>

      <div className="grid grid-cols-3 gap-3">
        <div className="space-y-2">
          <Label htmlFor="edit-cpu">CPU</Label>
          <Input
            id="edit-cpu"
            type="number"
            step="0.5"
            value={cpuLimit}
            onChange={(e) => setCpuLimit(Number(e.target.value))}
            className={brandInputClass}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="edit-mem">Memory (MB)</Label>
          <Input
            id="edit-mem"
            type="number"
            value={memoryMb}
            onChange={(e) => setMemoryMb(Number(e.target.value))}
            className={brandInputClass}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="edit-disk">Disk (MB)</Label>
          <Input
            id="edit-disk"
            type="number"
            value={diskMb}
            onChange={(e) => setDiskMb(Number(e.target.value))}
            className={brandInputClass}
          />
        </div>
      </div>

      {/* Pricing Estimate */}
      <div className="rounded-md border border-brand-main-700/60 bg-brand-main-900/30 p-3 space-y-2">
        <div className="text-[11px] font-medium uppercase tracking-wider text-white/50 light:text-black/50">
          Estimated Cost
        </div>
        <div className="grid grid-cols-3 gap-2">
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-white/45 light:text-black/45">
              Per hour
            </p>
            <p className="text-sm font-semibold text-white light:text-brand-main-50">
              {formatCurrency(estimatedPricing.hourly)}
            </p>
          </div>
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-white/45 light:text-black/45">
              Per day
            </p>
            <p className="text-sm font-semibold text-white light:text-brand-main-50">
              {formatCurrency(estimatedPricing.daily)}
            </p>
          </div>
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-white/45 light:text-black/45">
              Per month
            </p>
            <p className="text-sm font-semibold text-white light:text-brand-main-50">
              {formatCurrency(estimatedPricing.monthly)}
            </p>
          </div>
        </div>
      </div>

      <div className="space-y-2">
        <Label>Network Mode</Label>
        <Select value={networkMode} onValueChange={setNetworkMode}>
          <SelectTrigger className={brandSelectTriggerClass}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent className={brandSelectContentClass}>
            <SelectItem value="allow">Allow</SelectItem>
            <SelectItem value="deny">Deny</SelectItem>
            <SelectItem value="egress-only">Egress Only</SelectItem>
          </SelectContent>
        </Select>
      </div>
      <div className="flex items-center justify-between rounded-md border border-brand-main-800/70 bg-brand-main-900/30 px-3 py-2">
        <div className="space-y-0.5">
          <Label className="text-xs text-white/75 light:text-black/75">
            SSH Enabled
          </Label>
          <p className="text-[11px] text-white/40 light:text-black/40">
            Allow SSH connections into the instance sandbox
          </p>
        </div>
        <Switch checked={sshEnabled} onCheckedChange={setSshEnabled} />
      </div>

      {/* GitHub Source */}
      <div className="space-y-3 rounded-md border border-brand-main-700/80 bg-brand-main-900/25 p-3">
        <div className="text-[11px] font-medium uppercase tracking-wider text-white/50 light:text-black/50">
          GitHub Source (optional)
        </div>

        <div className="space-y-1">
          <Label className="text-xs text-white/60 light:text-black/60">
            GitHub Installation
          </Label>
          <Select
            value={gitInstallationId || '__none__'}
            onValueChange={(value) =>
              setGitInstallationId(value === '__none__' ? '' : value)
            }
          >
            <SelectTrigger className={brandSelectTriggerClass}>
              <SelectValue
                placeholder={
                  gitHubInstallationsLoading
                    ? 'Loading installations...'
                    : 'Select installation'
                }
              />
            </SelectTrigger>
            <SelectContent className={brandSelectContentClass}>
              <SelectItem value="__none__">None</SelectItem>
              {gitHubInstallations.map((inst) => (
                <SelectItem
                  key={inst.installationId}
                  value={String(inst.installationId)}
                >
                  {inst.accountLogin} ({inst.accountType})
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {gitHubInstallations.length === 0 && !gitHubInstallationsLoading && (
            <p className="text-[11px] text-white/35 light:text-black/35">
              No linked GitHub installations found. Connect GitHub in Settings.
            </p>
          )}
        </div>

        {selectedGitInstallationId > 0 && (
          <div className="space-y-1">
            <Label className="text-xs text-white/60 light:text-black/60">
              Repository
            </Label>
            <Select
              value={
                selectedRepoIsInList && parsedRepo
                  ? parsedRepo.fullName
                  : '__custom__'
              }
              onValueChange={(value) => {
                if (value === '__custom__') return
                setGitRepoUrl(value)
                const selectedRepo = gitHubRepos.find(
                  (repo) => repo.fullName === value,
                )
                if (selectedRepo && !gitBranch)
                  setGitBranch(selectedRepo.defaultBranch || '')
              }}
            >
              <SelectTrigger className={brandSelectTriggerClass}>
                <SelectValue
                  placeholder={
                    gitHubReposLoading
                      ? 'Loading repositories...'
                      : 'Select repository'
                  }
                />
              </SelectTrigger>
              <SelectContent className={brandSelectContentClass}>
                <SelectItem value="__custom__">
                  Custom / manual input
                </SelectItem>
                {gitHubRepos.map((repo) => (
                  <SelectItem key={repo.id} value={repo.fullName}>
                    {repo.fullName}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}

        {selectedGitInstallationId > 0 && parsedRepo && (
          <div className="space-y-1">
            <Label className="text-xs text-white/60 light:text-black/60">
              Branch
            </Label>
            <Select
              value={gitBranch || '__default__'}
              onValueChange={(value) =>
                setGitBranch(value === '__default__' ? '' : value)
              }
            >
              <SelectTrigger className={brandSelectTriggerClass}>
                <SelectValue
                  placeholder={
                    gitHubBranchesLoading
                      ? 'Loading branches...'
                      : 'Select branch'
                  }
                />
              </SelectTrigger>
              <SelectContent className={brandSelectContentClass}>
                <SelectItem value="__default__">Default branch</SelectItem>
                {gitHubBranches.map((branch) => (
                  <SelectItem key={branch.name} value={branch.name}>
                    {branch.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        )}

        {!selectedGitInstallationId && (
          <>
            <div className="space-y-1">
              <Label className="text-xs text-white/60 light:text-black/60">
                Git Repo URL
              </Label>
              <Input
                value={gitRepoUrl}
                onChange={(e) => setGitRepoUrl(e.target.value)}
                placeholder="https://github.com/org/repo"
                className={brandInputClass}
              />
            </div>
            <div className="space-y-1">
              <Label className="text-xs text-white/60 light:text-black/60">
                Git Branch
              </Label>
              <Input
                value={gitBranch}
                onChange={(e) => setGitBranch(e.target.value)}
                placeholder="main"
                className={brandInputClass}
              />
            </div>
          </>
        )}
      </div>

      <div className="flex justify-end">
        <Button onClick={handleSave} disabled={updateMutation.isPending}>
          {updateMutation.isPending ? 'Saving...' : 'Save Sandbox Config'}
        </Button>
      </div>
    </div>
  )
}

// ─── Links Tab ───────────────────────────────────────────────────────

function LinksTab({ trooperId }: { trooperId: string }) {
  const { data } = useTrooperLinks(trooperId)
  const links = data?.links ?? []
  const createLinkMutation = useCreateTrooperLink()
  const deleteLinkMutation = useDeleteTrooperLink()

  const [targetType, setTargetType] = useState('trooper')
  const [targetId, setTargetId] = useState('')
  const [targetName, setTargetName] = useState('')
  const [linkType, setLinkType] = useState('peer')

  function handleAddLink() {
    if (!targetId.trim()) {
      toast.error('Target ID is required')
      return
    }
    createLinkMutation.mutate(
      {
        sourceTrooperId: trooperId,
        targetType,
        targetId: targetId.trim(),
        targetName: targetName.trim() || undefined,
        linkType,
      },
      {
        onSuccess: () => {
          toast.success('Link created')
          setTargetId('')
          setTargetName('')
        },
        onError: (e) => toast.error(`Failed: ${e.message}`),
      },
    )
  }

  return (
    <div className="space-y-4">
      <div className="text-[11px] text-white/45 light:text-black/45 uppercase tracking-wider">
        Connections ({links.length})
      </div>

      {links.length > 0 ? (
        <div className="space-y-2">
          {links.map((link) => (
            <div
              key={link.id}
              className="flex items-center justify-between p-2.5 rounded-md bg-brand-main-900/60 border border-brand-main-600"
            >
              <div className="flex items-center gap-2">
                <span className="px-1.5 py-0.5 rounded text-[10px] font-medium bg-purple-500/20 text-purple-300 light:text-purple-600">
                  {link.targetType}
                </span>
                <span className="text-sm text-zinc-200 light:text-zinc-800 font-medium">
                  {link.targetName || link.targetId}
                </span>
                <span className="text-[10px] text-zinc-500 light:text-zinc-600">
                  {link.linkType}
                </span>
              </div>
              <button
                type="button"
                onClick={() =>
                  deleteLinkMutation.mutate(link.id, {
                    onSuccess: () => toast.success('Link removed'),
                    onError: (e) => toast.error(`Failed: ${e.message}`),
                  })
                }
                disabled={deleteLinkMutation.isPending}
                className="p-1 rounded hover:bg-danger-surface-strong hover:text-danger transition-colors"
              >
                <Trash2 size={14} />
              </button>
            </div>
          ))}
        </div>
      ) : (
        <div className="text-sm text-brand-main-200 py-4 text-center">
          No links yet
        </div>
      )}

      <div className="border-t border-brand-main-700/60 pt-4 space-y-3">
        <div className="text-xs font-medium text-brand-main-400 uppercase tracking-wider">
          Add Link
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="space-y-2">
            <Label>Target Type</Label>
            <Select value={targetType} onValueChange={setTargetType}>
              <SelectTrigger className={brandSelectTriggerClass}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent className={brandSelectContentClass}>
                <SelectItem value="trooper">Instance</SelectItem>
                <SelectItem value="agent">Agent</SelectItem>
                <SelectItem value="human">Human</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="space-y-2">
            <Label>Link Type</Label>
            <Select value={linkType} onValueChange={setLinkType}>
              <SelectTrigger className={brandSelectTriggerClass}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent className={brandSelectContentClass}>
                <SelectItem value="peer">Peer</SelectItem>
                <SelectItem value="collaborator">Collaborator</SelectItem>
                <SelectItem value="supervisor">Supervisor</SelectItem>
                <SelectItem value="subordinate">Subordinate</SelectItem>
              </SelectContent>
            </Select>
          </div>
        </div>
        <div className="space-y-2">
          <Label htmlFor="link-target-id">Target ID</Label>
          <Input
            id="link-target-id"
            value={targetId}
            onChange={(e) => setTargetId(e.target.value)}
            placeholder="UUID of the target"
            className={brandInputClass}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="link-target-name">Target Name (optional)</Label>
          <Input
            id="link-target-name"
            value={targetName}
            onChange={(e) => setTargetName(e.target.value)}
            placeholder="Display name"
            className={brandInputClass}
          />
        </div>
        <Button onClick={handleAddLink} disabled={createLinkMutation.isPending}>
          {createLinkMutation.isPending ? 'Adding...' : 'Add Link'}
        </Button>
      </div>
    </div>
  )
}

// ─── Workers Tab ─────────────────────────────────────────────────────

// ─── Trooper Session Tab ───────────────────────────────────────────

function TrooperSessionTab({ trooperId }: { trooperId: string }) {
  const { sessionId, startSession, isStreaming, events, resetSessionPointer } =
    useTrooperSession(trooperId)
  // Only query the DB for real session IDs — temp IDs (ws-pending-*) are store-only.
  const isRealSessionId = !!sessionId && !sessionId.startsWith('ws-pending-')
  const sessionQuery = useSession_(isRealSessionId ? sessionId : '')
  const {
    data: session,
    isLoading: isSessionLoading,
    isError: isSessionError,
  } = sessionQuery
  const [userInput, setUserInput] = useState('')
  const hasStoreEvents = events.length > 0

  // Retry the session query when it fails but we have store events (CQRS lag).
  // The session was just created — the projection simply hasn't caught up yet.
  useEffect(() => {
    if (!isSessionError || !hasStoreEvents) return
    const timer = setTimeout(() => {
      sessionQuery.refetch()
    }, 1500)
    return () => clearTimeout(timer)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isSessionError, hasStoreEvents])

  useEffect(() => {
    if (!sessionId || !isSessionError || isStreaming) return
    // Don't reset the pointer if we still have SSE events in the store —
    // the session exists but CQRS projection hasn't caught up yet.
    if (hasStoreEvents) return
    const errorText = String(sessionQuery.error?.message ?? '').toLowerCase()
    const isNotFound =
      errorText.includes('not found') ||
      errorText.includes('404') ||
      errorText.includes('unknown session')
    if (!isNotFound) return
    resetSessionPointer()
  }, [
    sessionId,
    isSessionError,
    isStreaming,
    hasStoreEvents,
    resetSessionPointer,
    sessionQuery.error?.message,
  ])

  // Create a stub session so SessionTimeline can mount immediately while the DB catch-up fetch is in flight.
  // Once the real session loads from useSession_(), it replaces the stub seamlessly.
  // We keep the stub visible while streaming, loading, OR when store has events (CQRS lag),
  // so that SSE events aren't lost by unmounting SessionTimeline prematurely.
  const effectiveSession = useMemo(() => {
    if (session) return session
    if (!sessionId) return null
    // Keep the stub alive if the store has events (stream completed but DB hasn't caught up).
    if (hasStoreEvents || isStreaming || isSessionLoading) {
      return create(AgentSessionSchema, {
        id: sessionId,
        status: SessionStatus.RUNNING,
        agentId: '',
        tenantId: '',
        turns: [],
        turnCount: 0,
        totalTokens: 0,
      })
    }
    return null
  }, [session, sessionId, isSessionLoading, isStreaming, hasStoreEvents])

  const handleSend = useCallback(async () => {
    const text = userInput.trim()
    if (!text) return
    setUserInput('')
    await startSession(text)
  }, [userInput, startSession])

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent) => {
      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault()
        handleSend()
      }
    },
    [handleSend],
  )

  // Once we have a session (real or stub), delegate entirely to SessionTimeline
  if (effectiveSession) {
    return (
      <div className="flex flex-col h-full w-full">
        <div className="flex-1 overflow-hidden">
          <SessionTimeline session={effectiveSession} />
        </div>
      </div>
    )
  }

  // Initial state — no session yet, show chat input to start one
  return (
    <div className="flex flex-col h-full">
      <div className="flex-1 flex flex-col items-center justify-center text-brand-main-300">
        <Sparkles className="w-8 h-8 mb-3 text-brand-secondary-500/30" />
        <p className="text-sm">Start a conversation with the instance agent</p>
      </div>
      <div className="shrink-0 border-t border-brand-main-800/30">
        <div className="max-w-3xl mx-auto px-4 py-3">
          <div className="relative rounded border border-brand-main-600 bg-brand-main-950 focus-within:ring-1 focus-within:ring-brand-secondary-500 transition-colors">
            <textarea
              value={userInput}
              onChange={(e) => setUserInput(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="Start an instance session..."
              rows={1}
              className="w-full bg-transparent text-sm text-white light:text-brand-main-50 placeholder:text-white/25 light:placeholder:text-black/25 resize-none outline-none max-h-32 scrollbar-thin px-3 pt-3 pb-1"
              disabled={isStreaming}
            />
            <div className="flex items-center justify-between px-2 pb-2">
              <div />
              <div className="flex items-center gap-2">
                {userInput.trim() && (
                  <span className="text-[11px] text-brand-main-300 font-light hidden sm:flex items-center gap-1 select-none">
                    <kbd className="bg-white/10 light:bg-black/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">
                      ↵
                    </kbd>
                    to send ·
                    <kbd className="bg-white/10 light:bg-black/10 px-1.5 py-0.5 rounded text-[10px] font-mono opacity-50">
                      ⇧↵
                    </kbd>
                    for newline
                  </span>
                )}
                {userInput.trim() && (
                  <Button
                    size="xs"
                    variant="default"
                    type="button"
                    onClick={handleSend}
                    disabled={isStreaming}
                  >
                    <ArrowUp className="w-4 h-4" />
                  </Button>
                )}
              </div>
            </div>
          </div>
        </div>
      </div>
    </div>
  )
}

// ─── Workers Tab ─────────────────────────────────────────────────────

function WorkersTab({
  trooper,
}: {
  trooper: { id: string; workers?: { maxConcurrentWorkers: number } }
}) {
  const updateMutation = useUpdateTrooper()
  const [maxConcurrentWorkers, setMaxConcurrentWorkers] = useState(
    trooper.workers?.maxConcurrentWorkers ?? 3,
  )

  function handleSave() {
    updateMutation.mutate(
      {
        id: trooper.id,
        workers: { maxConcurrentWorkers } as any,
      },
      {
        onSuccess: () => toast.success('Workers config updated'),
        onError: (e) => toast.error(`Failed: ${e.message}`),
      },
    )
  }

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Label htmlFor="edit-workers">Max Concurrent Workers</Label>
        <Input
          id="edit-workers"
          type="number"
          value={maxConcurrentWorkers}
          onChange={(e) => setMaxConcurrentWorkers(Number(e.target.value))}
          className={`${brandInputClass} w-40`}
        />
        <p className="text-[11px] text-white/40 light:text-black/40">
          Maximum number of parallel worker branches in this instance
        </p>
      </div>
      <div className="flex justify-end">
        <Button onClick={handleSave} disabled={updateMutation.isPending}>
          {updateMutation.isPending ? 'Saving...' : 'Save Workers Config'}
        </Button>
      </div>
    </div>
  )
}
