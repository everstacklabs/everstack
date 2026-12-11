import { SlidingTabsList, SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS } from '@/components/layout/shell/sliding-tabs'
import { useState, useMemo, useCallback, useEffect } from 'react'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { Trash2, Sparkles, ArrowUp } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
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
import {
  SessionTimeline,
  TranscriptSkeleton,
} from '@/components/deployments/agents/session-timeline'
import { ChatTranscript } from '@/components/deployments/agents/chat-presentation'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { cn } from '@/lib/utils'
import { COMPOSER_FRAME } from '@/components/home/home-layout'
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

// Form controls take the design system's own finish; these stay as hooks
// for layout only.
const brandSelectTriggerClass = 'w-full'
const brandSelectContentClass = ''
const brandInputClass = ''
const brandTextareaClass = ''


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

// Same tones as the agent list: colour for running, work in flight and
// failure; idle and ended states read as neutral words.
const STATUS_TONE: Record<string, { tone: SandboxTone; busy?: boolean }> = {
  created: { tone: 'idle' },
  provisioning: { tone: 'warn', busy: true },
  running: { tone: 'ok' },
  sleeping: { tone: 'idle' },
  waking: { tone: 'warn', busy: true },
  failed: { tone: 'bad' },
  terminated: { tone: 'idle' },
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
  const navigate = useNavigate()

  if (isLoading) {
    // The session tab opens first: hold its shape while the instance loads.
    return (
      <div className="flex h-full w-full flex-col overflow-hidden">
        <ChatTranscript>
          <TranscriptSkeleton />
        </ChatTranscript>
      </div>
    )
  }

  if (error || !trooper) {
    return (
      <ListEmpty
        icon="lucide:triangle-alert"
        title={error ? 'Could not load this instance' : 'Instance not found'}
        action={
          <Button
            variant="outline"
            onClick={() => void navigate({ to: '/deployments/troopers' })}
          >
            Back to instances
          </Button>
        }
      >
        {error?.message}
      </ListEmpty>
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
      <div className="text-[11px] text-brand-main-400">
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
      <div className="text-[10px] text-brand-main-400 font-medium mb-1">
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

  return (
    <div className="space-y-4">
      <div className="space-y-2">
        <Label htmlFor="edit-model">Model</Label>
        {gatewayModels.length > 0 ? (
          <Select value={model} onValueChange={setModel}>
            <SelectTrigger id="edit-model" className={brandSelectTriggerClass}>
              <SelectValue
                placeholder={
                  modelsLoading ? 'Loading models...' : 'Select a model'
                }
              />
            </SelectTrigger>
            <SelectContent className={brandSelectContentClass}>
              {gatewayModels.map((group) => (
                <SelectGroup key={group.provider}>
                  <SelectLabel>{group.provider}</SelectLabel>
                  {group.models.map((m) => (
                    <SelectItem key={m} value={m}>
                      {m}
                    </SelectItem>
                  ))}
                </SelectGroup>
              ))}
            </SelectContent>
          </Select>
        ) : (
          <Input
            id="edit-model"
            value={model}
            onChange={(e) => setModel(e.target.value)}
            placeholder="anthropic/claude-sonnet-4-20250514"
            className={brandInputClass}
          />
        )}
      </div>
      <div className="space-y-2">
        <Label htmlFor="edit-prompt">System Prompt</Label>
        <Textarea
          id="edit-prompt"
          value={systemPrompt}
          onChange={(e) => setSystemPrompt(e.target.value)}
          placeholder="You are a helpful assistant..."
          className={`${brandTextareaClass} h-40 font-mono text-xs`}
        />
      </div>

      {functions.length > 0 && (
        <div className="space-y-2">
          <Label>
            Tools
            {selectedTools.length > 0 && (
              <span className="ml-1 text-xs text-brand-main-400">
                ({selectedTools.length})
              </span>
            )}
          </Label>
          <div className="flex flex-wrap gap-2 max-h-36 overflow-y-auto p-2 rounded-md border border-brand-main-800">
            {functions.map((fn) => (
              <Button
                key={fn.name}
                type="button"
                variant="outline"
                size="xs"
                aria-pressed={selectedTools.includes(fn.name)}
                onClick={() => toggleTool(fn.name)}
                className={cn(
                  'px-2 font-normal text-brand-main-300',
                  selectedTools.includes(fn.name) &&
                    'border-brand-secondary-500/60 bg-[var(--es-press)] text-brand-main-50',
                )}
              >
                {fn.name}
              </Button>
            ))}
          </div>
        </div>
      )}

      <div className="grid grid-cols-2 gap-3">
        <div className="space-y-2">
          <Label htmlFor="edit-turns">Max Turns</Label>
          <Input
            id="edit-turns"
            type="number"
            value={maxTurns}
            onChange={(e) => setMaxTurns(Number(e.target.value))}
            className={brandInputClass}
          />
        </div>
        <div className="space-y-2">
          <Label htmlFor="edit-tcpt">Max Tool Calls/Turn</Label>
          <Input
            id="edit-tcpt"
            type="number"
            value={maxToolCallsPerTurn}
            onChange={(e) => setMaxToolCallsPerTurn(Number(e.target.value))}
            className={brandInputClass}
          />
        </div>
      </div>
      <div className="flex justify-end">
        <Button onClick={handleSave} disabled={updateMutation.isPending}>
          {updateMutation.isPending ? 'Saving...' : 'Save Agent Config'}
        </Button>
      </div>
    </div>
  )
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
      <div className="es-raised flex items-center gap-2 rounded-md px-3 py-2">
        <span className="text-[11px] text-brand-main-400">
          Sandbox Image
        </span>
        <span className="font-mono text-xs text-brand-main-200">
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
        <div className="text-[11px] font-medium text-brand-main-300">
          Estimated Cost
        </div>
        <div className="grid grid-cols-3 gap-2">
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-brand-main-400">
              Per hour
            </p>
            <p className="text-sm font-semibold text-brand-main-50">
              {formatCurrency(estimatedPricing.hourly)}
            </p>
          </div>
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-brand-main-400">
              Per day
            </p>
            <p className="text-sm font-semibold text-brand-main-50">
              {formatCurrency(estimatedPricing.daily)}
            </p>
          </div>
          <div className="rounded bg-brand-main-900/40 px-2.5 py-2">
            <p className="text-[10px] text-brand-main-400">
              Per month
            </p>
            <p className="text-sm font-semibold text-brand-main-50">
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
          <Label className="text-xs text-brand-main-200">
            SSH Enabled
          </Label>
          <p className="text-[11px] text-brand-main-400">
            Allow SSH connections into the instance sandbox
          </p>
        </div>
        <Switch checked={sshEnabled} onCheckedChange={setSshEnabled} />
      </div>

      {/* GitHub Source */}
      <div className="space-y-3 rounded-md border border-brand-main-700/80 bg-brand-main-900/25 p-3">
        <div className="text-[11px] font-medium text-brand-main-300">
          GitHub Source (optional)
        </div>

        <div className="space-y-1">
          <Label className="text-xs text-brand-main-300">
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
            <p className="text-[11px] text-brand-main-400">
              No linked GitHub installations found. Connect GitHub in Settings.
            </p>
          )}
        </div>

        {selectedGitInstallationId > 0 && (
          <div className="space-y-1">
            <Label className="text-xs text-brand-main-300">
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
            <Label className="text-xs text-brand-main-300">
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
              <Label className="text-xs text-brand-main-300">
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
              <Label className="text-xs text-brand-main-300">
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
      <div className="text-[11px] text-brand-main-400">
        Connections ({links.length})
      </div>

      {links.length > 0 ? (
        <div className="space-y-2">
          {links.map((link) => (
            <div
              key={link.id}
              className="es-raised flex items-center justify-between rounded-md p-2.5"
            >
              <div className="flex items-center gap-2">
                <span className="rounded bg-[var(--es-hover)] px-1.5 py-0.5 text-[11px] font-medium text-brand-main-300">
                  {link.targetType}
                </span>
                <span className="text-sm font-medium text-brand-main-50">
                  {link.targetName || link.targetId}
                </span>
                <span className="text-[11px] text-brand-main-400">
                  {link.linkType}
                </span>
              </div>
              <Button
                type="button"
                variant="transparent"
                size="icon"
                aria-label="Remove link"
                onClick={() =>
                  deleteLinkMutation.mutate(link.id, {
                    onSuccess: () => toast.success('Link removed'),
                    onError: (e) => toast.error(`Failed: ${e.message}`),
                  })
                }
                disabled={deleteLinkMutation.isPending}
                className="size-7 text-brand-main-300 hover:text-danger"
              >
                <Trash2 className="size-3.5" />
              </Button>
            </div>
          ))}
        </div>
      ) : (
        <div className="py-4 text-center text-sm text-brand-main-400">
          No links yet
        </div>
      )}

      <div className="border-t border-brand-main-700/60 pt-4 space-y-3">
        <div className="text-xs font-medium text-brand-main-400">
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
  // Only query the DB for real session IDs: temp IDs (ws-pending-*) are store-only.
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
  // The session was just created: the projection simply hasn't caught up yet.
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
    // Don't reset the pointer if we still have SSE events in the store:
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

  // Initial state: no session yet, show chat input to start one
  return (
    <div className="flex flex-col h-full">
      <div className="flex flex-1 flex-col items-center justify-center text-brand-main-400">
        <Sparkles className="mb-3 size-6 text-brand-main-450" />
        <p className="text-sm">Start a conversation with the instance agent</p>
      </div>
      <div className="shrink-0 border-t border-[var(--es-edge)]">
        <div className="mx-auto max-w-3xl px-4 py-3">
          <div className={cn(COMPOSER_FRAME, 'relative bg-brand-main-950')}>
            <textarea
              value={userInput}
              onChange={(e) => setUserInput(e.target.value)}
              onKeyDown={handleKeyDown}
              placeholder="Start an instance session..."
              rows={1}
              className="max-h-32 w-full resize-none bg-transparent px-3 pb-1 pt-3 text-sm text-brand-main-50 outline-none scrollbar-thin placeholder:text-brand-main-400"
              disabled={isStreaming}
            />
            <div className="flex items-center justify-between px-2 pb-2">
              <div />
              <div className="flex items-center gap-2">
                {userInput.trim() && (
                  <span className="hidden select-none items-center gap-1 text-[11px] text-brand-main-400 sm:flex">
                    <kbd className="rounded bg-[var(--es-hover)] px-1.5 py-0.5 font-mono text-[11px] text-brand-main-300">
                      ↵
                    </kbd>
                    to send ·
                    <kbd className="rounded bg-[var(--es-hover)] px-1.5 py-0.5 font-mono text-[11px] text-brand-main-300">
                      ⇧↵
                    </kbd>
                    for newline
                  </span>
                )}
                {userInput.trim() && (
                  <Button
                    size="icon"
                    variant="default"
                    type="button"
                    aria-label="Send"
                    onClick={handleSend}
                    disabled={isStreaming}
                    className="size-7 rounded-lg"
                  >
                    <ArrowUp className="size-4" />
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
        <p className="text-[11px] text-brand-main-400">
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
