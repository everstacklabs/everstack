import { createFileRoute } from '@tanstack/react-router'
import { useEffect, useMemo, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useSession } from '@/hooks/auth'
import { listOrganizations, updateOrganization } from '@/server/organizations'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Icon } from '@iconify/react'

const {
  Card,
  CardContent,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Textarea,
  Button,
  Switch,
} = ui

export const Route = createFileRoute('/settings/general')({
  component: GeneralSettingsPage,
})

type DateFormat = 'mdy' | 'dmy' | 'ymd'
type Density = 'comfortable' | 'compact'
type LandingPage =
  | '/observability/logs'
  | '/gateway/config'
  | '/evaluations/datasets'
  | '/deployments/studio'
  | '/settings/general'

type GeneralPrefs = {
  workspaceDescription: string
  timezone: string
  dateFormat: DateFormat
  locale: string
  landingPage: LandingPage
  tablePageSize: string
  density: Density
  notifyProductUpdates: boolean
  notifySystemAlerts: boolean
  notifyWeeklySummary: boolean
  sessionTimeoutMinutes: string
  enforceMfa: boolean
}

const DEFAULT_PREFS: GeneralPrefs = {
  workspaceDescription: '',
  timezone: 'UTC',
  dateFormat: 'mdy',
  locale: 'en-US',
  landingPage: '/observability/logs',
  tablePageSize: '25',
  density: 'comfortable',
  notifyProductUpdates: true,
  notifySystemAlerts: true,
  notifyWeeklySummary: false,
  sessionTimeoutMinutes: '60',
  enforceMfa: false,
}

const TIMEZONE_OPTIONS = [
  'UTC',
  'America/New_York',
  'America/Chicago',
  'America/Denver',
  'America/Los_Angeles',
  'Europe/London',
  'Asia/Kolkata',
  'Asia/Tokyo',
]

function getStorageKey(orgId: string) {
  return `mf:general-settings:${orgId || 'default'}`
}

function loadPrefs(orgId: string): GeneralPrefs {
  if (typeof window === 'undefined') return DEFAULT_PREFS
  try {
    const raw = localStorage.getItem(getStorageKey(orgId))
    if (!raw) return DEFAULT_PREFS
    const parsed = JSON.parse(raw) as Partial<GeneralPrefs>
    return { ...DEFAULT_PREFS, ...parsed }
  } catch {
    return DEFAULT_PREFS
  }
}

function savePrefs(orgId: string, prefs: GeneralPrefs) {
  if (typeof window === 'undefined') return
  localStorage.setItem(getStorageKey(orgId), JSON.stringify(prefs))
}

/* ── Section wrapper ── */
function Section({
  icon,
  title,
  description,
  children,
  footer,
}: {
  icon: string
  title: string
  description: string
  children: React.ReactNode
  footer?: React.ReactNode
}) {
  return (
    <div className="space-y-2">
      <div className="flex items-center gap-2 px-0.5">
        <div className="p-1 rounded bg-brand-secondary-600/20 border border-brand-secondary-500/30">
          <Icon icon={icon} className="size-3.5 text-brand-secondary-300" />
        </div>
        <div>
          <h3 className="text-[13px] font-medium text-white">{title}</h3>
          <p className="text-[11px] text-white/40">{description}</p>
        </div>
      </div>
      <div className="rounded-lg border border-brand-main-600 bg-brand-main-900/50 px-3.5 py-3 space-y-3">
        {children}
        {footer && (
          <div className="flex justify-end">{footer}</div>
        )}
      </div>
    </div>
  )
}

/* ── Toggle row ── */
function ToggleRow({
  label,
  description,
  checked,
  onCheckedChange,
}: {
  label: string
  description: string
  checked: boolean
  onCheckedChange: (v: boolean) => void
}) {
  return (
    <div className="group flex items-center justify-between gap-4 rounded-lg border border-brand-main-600 bg-brand-main-800/40 px-3 py-2.5 transition-colors hover:bg-brand-main-800/60">
      <div className="min-w-0">
        <p className="text-sm text-white">{label}</p>
        <p className="text-xs text-white/40">{description}</p>
      </div>
      <Switch checked={checked} onCheckedChange={onCheckedChange} />
    </div>
  )
}

function GeneralSettingsPage() {
  const queryClient = useQueryClient()
  const { data: session } = useSession()
  const currentOrg = session?.user?.organizations?.[0]
  const orgId = currentOrg?.id ?? ''

  const [workspaceName, setWorkspaceName] = useState(currentOrg?.name ?? '')
  const [supportEmail, setSupportEmail] = useState('')
  const [prefs, setPrefs] = useState<GeneralPrefs>(DEFAULT_PREFS)

  const orgQuery = useQuery({
    queryKey: ['settings', 'general', 'organization', orgId],
    queryFn: async () => {
      const response = await listOrganizations()
      return response.organizations.find((item) => item.organization?.id === orgId) ?? null
    },
    enabled: !!orgId,
  })

  useEffect(() => {
    setPrefs(loadPrefs(orgId))
  }, [orgId])


  const updateOrgMutation = useMutation({
    mutationFn: async () => {
      if (!orgId) throw new Error('Organization not found')
      return updateOrganization({
        organizationId: orgId,
        name: workspaceName || undefined,
      })
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
      queryClient.invalidateQueries({ queryKey: ['settings', 'general', 'organization', orgId] })
      toast.success('Workspace profile saved')
    },
    onError: (error) => {
      toast.error((error as Error).message || 'Failed to save workspace profile')
    },
  })

  const metrics = useMemo(() => {
    const hasDescription = prefs.workspaceDescription.trim().length > 0
    const enabledNotifications = [
      prefs.notifyProductUpdates,
      prefs.notifySystemAlerts,
      prefs.notifyWeeklySummary,
    ].filter(Boolean).length
    return {
      profileStatus: hasDescription ? 'Configured' : 'Basic',
      notifications: enabledNotifications,
      security: prefs.enforceMfa ? 'Hardened' : 'Standard',
    }
  }, [prefs])

  const handleSaveLocalPrefs = (message: string) => {
    savePrefs(orgId, prefs)
    toast.success(message)
  }

  const handleExportMetadata = () => {
    const payload = {
      organization: {
        id: orgId,
        slug: currentOrg?.slug ?? '',
        name: workspaceName,
      },
      supportContactEmail: supportEmail,
      preferences: prefs,
      exportedAt: new Date().toISOString(),
    }

    const blob = new Blob([JSON.stringify(payload, null, 2)], { type: 'application/json' })
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `workspace-metadata-${currentOrg?.slug || 'workspace'}.json`
    document.body.appendChild(anchor)
    anchor.click()
    document.body.removeChild(anchor)
    URL.revokeObjectURL(url)

    toast.success('Workspace metadata exported')
  }

  const handleDangerAction = (actionLabel: string) => {
    toast.info(`${actionLabel} is not enabled yet.`)
  }

}
