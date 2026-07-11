import { useState, useMemo, useEffect, useCallback, useRef } from 'react'
import {
  X,
  Search,
  ChevronRight,
  Loader2,
  BookOpen,
  Sparkles,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useCreateTrooper } from '@/hooks/deployments/use-troopers'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { useFunctions } from '@/hooks/deployments/use-functions'
import {
  useGitHubInstallations,
  useGitHubRepositories,
  useGitHubBranches,
} from '@/hooks/integrations/use-github'
import { getApiBaseUrl } from '@/lib/api-url'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Button,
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
  Popover,
  PopoverTrigger,
  PopoverContent,
} = ui

const brandSelectTriggerClass =
  'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const brandSelectContentClass =
  'bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const brandInputClass = 'bg-brand-main-900 border-brand-main-600'
const brandTextareaClass =
  'bg-brand-main-900 border-brand-main-600 focus-visible:border-brand-secondary-500 focus-visible:ring-brand-secondary-500 focus-visible:ring-[1px]'

const TAB_TRIGGER_CLASS =
  'relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white light:hover:text-brand-main-50 transition-colors py-1 px-3'

const TROOPER_VM_IMAGE = 'ubuntu:22.04'


function formatCurrency(amount: number, currency = 'USD'): string {
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency,
    minimumFractionDigits: 2,
    maximumFractionDigits: 4,
  }).format(amount)
}

const DEFAULT_TROOPER_COLOR = '#64748b'

const TROOPER_COLORS = [
  { hex: '#64748b', label: 'Slate' },
  { hex: '#6b7280', label: 'Gray' },
  { hex: '#ef4444', label: 'Red' },
  { hex: '#f97316', label: 'Orange' },
  { hex: '#eab308', label: 'Yellow' },
  { hex: '#22c55e', label: 'Green' },
  { hex: '#14b8a6', label: 'Teal' },
  { hex: '#3b82f6', label: 'Blue' },
  { hex: '#6366f1', label: 'Indigo' },
  { hex: '#a855f7', label: 'Purple' },
  { hex: '#ec4899', label: 'Pink' },
  { hex: '#f43f5e', label: 'Rose' },
] as const

interface InstalledSkill {
  name: string
  description: string
  source: string
  content: string
  installed_at: string
}

interface RegistrySkill {
  source: string
  skillId: string
  name: string
  installs: number
}

type RegistryView = 'all-time' | 'trending' | 'hot'

const REGISTRY_VIEWS: { key: RegistryView; label: string }[] = [
  { key: 'all-time', label: 'All Time' },
  { key: 'trending', label: 'Trending' },
  { key: 'hot', label: 'Hot' },
]

function registryInstallSpec(skill: RegistrySkill): string {
  const repoName = skill.source.split('/').pop()
  if (repoName === skill.skillId) return skill.source
  return `${skill.source}/${skill.skillId}`
}

function formatInstalls(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`
  return String(n)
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

interface TrooperFormSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function TrooperFormSheet({
  open,
  onOpenChange,
}: TrooperFormSheetProps) {
  const createMutation = useCreateTrooper()
  const { data: gatewayModels = [], isLoading: modelsLoading } =
    useGatewayModels()
  const { data: functions = [] } = useFunctions()
  const {
    data: gitHubInstallations = [],
    isLoading: gitHubInstallationsLoading,
  } = useGitHubInstallations()
  const [activeTab, setActiveTab] = useState('general')

  // General
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [model, setModel] = useState('')
  const [color, setColor] = useState(DEFAULT_TROOPER_COLOR)
  const [icon, setIcon] = useState('')

  // Identity
  const [soulMd, setSoulMd] = useState('')
  const [identityMd, setIdentityMd] = useState('')
  const [userMd, setUserMd] = useState('')
  const [roleMd, setRoleMd] = useState('')

  // Agent
  const [systemPrompt, setSystemPrompt] = useState('')
  const [selectedTools, setSelectedTools] = useState<string[]>([])
  const [maxTurns, setMaxTurns] = useState(0)
  const [maxToolCallsPerTurn, setMaxToolCallsPerTurn] = useState(10)

  // Skills
  const [skills, setSkills] = useState<InstalledSkill[]>([])
  const [skillSpecInput, setSkillSpecInput] = useState('')
  const [skillResolving, setSkillResolving] = useState(false)
  const [skillSearch, setSkillSearch] = useState('')
  const [debouncedSkillSearch, setDebouncedSkillSearch] = useState('')
  const [registryView, setRegistryView] = useState<RegistryView>('all-time')
  const [registrySkills, setRegistrySkills] = useState<RegistrySkill[]>([])
  const [registryHasMore, setRegistryHasMore] = useState(false)
  const [registryPage, setRegistryPage] = useState(0)
  const [registryLoading, setRegistryLoading] = useState(false)
  const [searchResults, setSearchResults] = useState<RegistrySkill[]>([])
  const [searchCount, setSearchCount] = useState(0)
  const [searchLoading, setSearchLoading] = useState(false)
  const [customSkillOpen, setCustomSkillOpen] = useState(false)
  const skillsScrollRef = useRef<HTMLDivElement>(null)

  // Sandbox
  const [cpuLimit, setCpuLimit] = useState(1.0)
  const [memoryMb, setMemoryMb] = useState(512)
  const [diskMb, setDiskMb] = useState(2048)
  const [networkMode, setNetworkMode] = useState('allow')
  const [sshEnabled, setSshEnabled] = useState(false)
  const [gitRepoUrl, setGitRepoUrl] = useState('')
  const [gitBranch, setGitBranch] = useState('')
  const [gitInstallationId, setGitInstallationId] = useState('')

  // Advanced
  const [maxConcurrentWorkers, setMaxConcurrentWorkers] = useState(3)
  const [autoProvision, setAutoProvision] = useState(false)

  const isPending = createMutation.isPending
  const installedNames = useMemo(
    () => new Set(skills.map((s) => s.name.toLowerCase())),
    [skills],
  )

  const estimatedPricing = useMemo(() => {
    const memoryGb = memoryMb / 1024
    const diskGb = diskMb / 1024
    const daily = hourly * 24
    const monthly = daily * 30
    return { hourly, daily, monthly }
  }, [cpuLimit, memoryMb, diskMb])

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
  const selectedGitInstallationExists = useMemo(
    () =>
      gitHubInstallations.some(
        (inst) => String(inst.installationId) === gitInstallationId,
      ),
    [gitHubInstallations, gitInstallationId],
  )

  const toggleTool = (toolName: string) => {
    setSelectedTools((prev) =>
      prev.includes(toolName)
        ? prev.filter((t) => t !== toolName)
        : [...prev, toolName],
    )
  }

  // ─── Skills logic ────────────────────────────────────────────────
  const resolveAndInstallSkill = useCallback(async (spec: string) => {
    if (!spec.trim()) return
    setSkillResolving(true)
    try {
      const baseUrl = getApiBaseUrl()
      const res = await fetch(`${baseUrl}/v1/agents/skills/resolve`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ spec: spec.trim() }),
      })
      if (!res.ok) {
        const err = await res
          .json()
          .catch(() => ({ error: 'Failed to resolve skill' }))
        toast.error(err.error || 'Failed to resolve skill')
        return
      }
      const data = await res.json()
      const resolved: InstalledSkill[] = data.skills ?? []
      if (resolved.length === 0) {
        toast.error('No skills found')
        return
      }
      setSkills((prev) => {
        const existing = new Set(prev.map((s) => s.source))
        const newSkills = resolved.filter((s) => !existing.has(s.source))
        if (newSkills.length === 0) {
          toast.info('Skill already installed')
          return prev
        }
        toast.success(
          `Installed ${newSkills.length} skill${newSkills.length > 1 ? 's' : ''}`,
        )
        return [...prev, ...newSkills]
      })
      setSkillSpecInput('')
    } catch {
      toast.error('Failed to resolve skill')
    } finally {
      setSkillResolving(false)
    }
  }, [])

  const removeSkill = useCallback((source: string) => {
    setSkills((prev) => prev.filter((s) => s.source !== source))
  }, [])

  // Debounce skill search
  useEffect(() => {
    if (skillSearch.length === 0) {
      setDebouncedSkillSearch('')
      return
    }
    if (skillSearch.length < 2) return
    const timer = setTimeout(
      () => setDebouncedSkillSearch(skillSearch),
      Math.max(150, 350 - 50 * skillSearch.length),
    )
    return () => clearTimeout(timer)
  }, [skillSearch])

  // Fetch registry browse
  const fetchRegistryBrowse = useCallback(
    async (view: RegistryView, page: number, append: boolean) => {
      setRegistryLoading(true)
      try {
        const baseUrl = getApiBaseUrl()
        const res = await fetch(
          `${baseUrl}/v1/agents/skills/registry/browse?view=${view}&page=${page}`,
        )
        if (!res.ok) return
        const data = await res.json()
        const newSkills: RegistrySkill[] = data.skills ?? []
        setRegistrySkills((prev) =>
          append ? [...prev, ...newSkills] : newSkills,
        )
        setRegistryHasMore(data.hasMore ?? false)
        setRegistryPage(page)
      } catch {
        /* noop */
      } finally {
        setRegistryLoading(false)
      }
    },
    [],
  )

  // Fetch search results
  useEffect(() => {
    if (!debouncedSkillSearch || debouncedSkillSearch.length < 2) {
      setSearchResults([])
      return
    }
    let cancelled = false
    setSearchLoading(true)
    const baseUrl = getApiBaseUrl()
    fetch(
      `${baseUrl}/v1/agents/skills/registry/search?q=${encodeURIComponent(debouncedSkillSearch)}&limit=50`,
    )
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (cancelled || !data) return
        setSearchResults(data.skills ?? [])
        setSearchCount(data.count ?? 0)
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setSearchLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [debouncedSkillSearch])

  // Load initial browse on tab open / view change
  useEffect(() => {
    if (activeTab === 'skills' && !debouncedSkillSearch) {
      fetchRegistryBrowse(registryView, 0, false)
    }
  }, [activeTab, registryView, debouncedSkillSearch, fetchRegistryBrowse])

  // Infinite scroll
  const handleSkillsScroll = useCallback(() => {
    if (!registryHasMore || registryLoading || debouncedSkillSearch) return
    const el = skillsScrollRef.current?.closest(
      '[data-radix-scroll-area-viewport], [class*="overflow-y-auto"]',
    ) as HTMLElement | null
    if (!el) return
    const { scrollTop, scrollHeight, clientHeight } = el
    if (scrollHeight - scrollTop - clientHeight < 300)
      fetchRegistryBrowse(registryView, registryPage + 1, true)
  }, [
    registryHasMore,
    registryLoading,
    debouncedSkillSearch,
    registryView,
    registryPage,
    fetchRegistryBrowse,
  ])

  useEffect(() => {
    if (activeTab !== 'skills') return
    const sentinel = skillsScrollRef.current
    const el = sentinel?.closest(
      '[data-radix-scroll-area-viewport], [class*="overflow-y-auto"]',
    ) as HTMLElement | null
    if (!el) return
    el.addEventListener('scroll', handleSkillsScroll)
    return () => el.removeEventListener('scroll', handleSkillsScroll)
  }, [handleSkillsScroll, activeTab])

  const displayedRegistrySkills = debouncedSkillSearch
    ? searchResults
    : registrySkills
  const isRegistryLoading = debouncedSkillSearch
    ? searchLoading
    : registryLoading

  // ─── Reset ───────────────────────────────────────────────────────
  useEffect(() => {
    if (!open) return
    setActiveTab('general')
    setName('')
    setDescription('')
    setModel('')
    setColor(DEFAULT_TROOPER_COLOR)
    setIcon('')
    setSoulMd('')
    setIdentityMd('')
    setUserMd('')
    setRoleMd('')
    setSystemPrompt('')
    setSelectedTools([])
    setMaxTurns(0)
    setMaxToolCallsPerTurn(10)
    setSkills([])
    setSkillSpecInput('')
    setSkillSearch('')
    setDebouncedSkillSearch('')
    setRegistryView('all-time')
    setRegistrySkills([])
    setRegistryPage(0)
    setSearchResults([])
    setCustomSkillOpen(false)
    setCpuLimit(1.0)
    setMemoryMb(512)
    setDiskMb(2048)
    setNetworkMode('allow')
    setSshEnabled(false)
    setGitRepoUrl('')
    setGitBranch('')
    setGitInstallationId('')
    setMaxConcurrentWorkers(3)
    setAutoProvision(false)
  }, [open])


}
