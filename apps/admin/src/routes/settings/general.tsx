import { createFileRoute } from '@tanstack/react-router'
import { useEffect, useState } from 'react'
import { z } from 'zod'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCurrentWorkspace, useSession } from '@/hooks/auth'
import {
  listOrganizations,
  updateOrganization,
  updateWorkspace,
} from '@/server/organizations'
import { isCloudManaged } from '@/lib/cloud-mode'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { Building2, Download } from 'lucide-react'
import { InterfaceDensityCards } from '@/components/common/interface-density-cards'
import {
  CARD,
  SettingsCard,
  SettingsRow,
  SettingsSelect,
} from '@/components/deployments/sandbox/settings-rows'
import {
  DEFAULT_INTERFACE_DENSITY,
  type InterfaceDensity,
  persistInterfaceDensity,
  readStoredInterfaceDensity,
} from '@/lib/interface-density'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import { replayMask } from '@/lib/replay-privacy'

const { Input, Textarea, Button, Switch } = ui

const GENERAL_TABS = ['profile', 'regional', 'interface', 'security', 'danger'] as const
type GeneralTab = (typeof GENERAL_TABS)[number]

const generalSearchSchema = z.object({
  tab: z.enum(GENERAL_TABS).optional().catch(undefined),
})

/** The open view is remembered between visits. */
const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/settings/general')({
  component: GeneralSettingsPage,
  validateSearch: generalSearchSchema,
  beforeLoad: restorePageMemory('settings-general', MEMORY_KEYS, (s) => generalSearchSchema.safeParse(s).success),
})

type DateFormat = 'mdy' | 'dmy' | 'ymd'
type LandingPage =
  | '/observability/logs'
  | '/gateway/config'
  | '/evaluations/datasets'
  | '/deployments/studio'
  | '/settings/general'

type GeneralPrefs = {
  instanceDescription: string
  timezone: string
  dateFormat: DateFormat
  locale: string
  landingPage: LandingPage
  tablePageSize: string
  density: InterfaceDensity
  sessionTimeoutMinutes: string
  enforceMfa: boolean
}

const DEFAULT_PREFS: GeneralPrefs = {
  instanceDescription: '',
  timezone: 'UTC',
  dateFormat: 'mdy',
  locale: 'en-US',
  landingPage: '/observability/logs',
  tablePageSize: '25',
  density: DEFAULT_INTERFACE_DENSITY,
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


/**
 * Keys an earlier version stored for email toggles nothing ever read. They
 * are dropped on load so the next save clears them from storage.
 */
const RETIRED_PREF_KEYS = [
  'notifyProductUpdates',
  'notifySystemAlerts',
  'notifyWeeklySummary',
] as const

function getStorageKey(orgId: string) {
  return `mf:general-settings:${orgId || 'default'}`
}

function loadPrefs(orgId: string): GeneralPrefs {
  if (typeof window === 'undefined') return DEFAULT_PREFS
  try {
    const raw = localStorage.getItem(getStorageKey(orgId))
    if (!raw) return DEFAULT_PREFS
    const parsed = JSON.parse(raw) as Partial<GeneralPrefs>
    for (const key of RETIRED_PREF_KEYS) {
      delete (parsed as Record<string, unknown>)[key]
    }
    const legacyParsed = parsed as Partial<GeneralPrefs> & {
      trooperDescription?: string
    }
    return {
      ...DEFAULT_PREFS,
      ...parsed,
      instanceDescription:
        parsed.instanceDescription ??
        legacyParsed.trooperDescription ??
        DEFAULT_PREFS.instanceDescription,
      density:
        readStoredInterfaceDensity() ?? parsed.density ?? DEFAULT_PREFS.density,
    }
  } catch {
    return DEFAULT_PREFS
  }
}

function savePrefs(orgId: string, prefs: GeneralPrefs) {
  if (typeof window === 'undefined') return
  persistInterfaceDensity(prefs.density)
  localStorage.setItem(getStorageKey(orgId), JSON.stringify(prefs))
}

function getDefaultInstanceName(workspaceName?: string) {
  const name = workspaceName?.trim()
  if (name) return name
  return isCloudManaged() ? 'Managed Instance' : 'Localhost'
}

function GeneralSettingsPage() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const tab: GeneralTab = search.tab ?? 'profile'
  useRememberPage('settings-general', { tab: search.tab }, MEMORY_KEYS)
  const queryClient = useQueryClient()
  const { data: session } = useSession()
  const { data: workspace } = useCurrentWorkspace()
  const currentOrg = session?.user?.organizations?.[0]
  const orgId = currentOrg?.id ?? ''

  const [instanceName, setInstanceName] = useState('')
  const [supportEmail, setSupportEmail] = useState('')
  const [prefs, setPrefs] = useState<GeneralPrefs>(DEFAULT_PREFS)

  const orgQuery = useQuery({
    queryKey: ['settings', 'general', 'organization', orgId],
    queryFn: async () => {
      const response = await listOrganizations()
      return (
        response.organizations.find(
          (item) => item.organization?.id === orgId,
        ) ?? null
      )
    },
    enabled: !!orgId,
  })

  const organization = orgQuery.data?.organization

  useEffect(() => {
    setPrefs(loadPrefs(orgId))
  }, [orgId])


  const updateOrgMutation = useMutation({
    mutationFn: async () => {
      if (!orgId) throw new Error('Organization not found')

      const updates: Array<Promise<unknown>> = []
      const nextInstanceName = instanceName.trim()
      const currentInstanceName = getDefaultInstanceName(workspace?.name)
      const nextSupportEmail = supportEmail.trim()

      if (
        workspace?.id &&
        nextInstanceName &&
        nextInstanceName !== currentInstanceName
      ) {
        updates.push(
          updateWorkspace({
            workspaceId: workspace.id,
            name: nextInstanceName,
          }),
        )
      }

      if (nextSupportEmail !== currentSupportEmail) {
        updates.push(
          updateOrganization({
            organizationId: orgId,
          }),
        )
      }

      await Promise.all(updates)
    },
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['auth', 'session'] })
      queryClient.invalidateQueries({
        queryKey: ['settings', 'general', 'organization', orgId],
      })
      queryClient.invalidateQueries({
        queryKey: ['workspace', 'current', orgId],
      })
      toast.success('General settings saved')
    },
    onError: (error) => {
      toast.error((error as Error).message || 'Failed to save general settings')
    },
  })

  const handleSaveLocalPrefs = (message: string) => {
    savePrefs(orgId, prefs)
    toast.success(message)
  }

  const handleDensityChange = (density: InterfaceDensity) => {
    const nextPrefs = { ...prefs, density }
    persistInterfaceDensity(density)
    setPrefs(nextPrefs)
    savePrefs(orgId, nextPrefs)
    toast.success('Interface density updated')
  }

  const handleExportMetadata = () => {
    const payload = {
      organization: {
        id: orgId,
        slug: currentOrg?.slug ?? '',
        name: instanceName,
      },
      supportContactEmail: supportEmail,
      preferences: prefs,
      exportedAt: new Date().toISOString(),
    }

    const blob = new Blob([JSON.stringify(payload, null, 2)], {
      type: 'application/json',
    })
    const url = URL.createObjectURL(blob)
    const anchor = document.createElement('a')
    anchor.href = url
    anchor.download = `instance-metadata-${currentOrg?.slug || 'instance'}.json`
    document.body.appendChild(anchor)
    anchor.click()
    document.body.removeChild(anchor)
    URL.revokeObjectURL(url)

    toast.success('Instance metadata exported')
  }

  const handleDangerAction = (actionLabel: string) => {
    toast.info(`${actionLabel} is not enabled yet.`)
  }

  return (
    <div className="flex h-full w-full flex-col">
      <PageToolbar>
        <PageViews<GeneralTab>
          label="General settings views"
          value={tab}
          onChange={(value) => navigate({ search: { tab: value === 'profile' ? undefined : value }, replace: true })}
          tabs={[
            { key: 'profile', label: 'Profile' },
            { key: 'regional', label: 'Regional' },
            { key: 'interface', label: 'Interface' },
            { key: 'security', label: 'Security' },
            { key: 'danger', label: 'Danger zone' },
          ]}
        />
      </PageToolbar>

      <div className="min-h-0 flex-1 overflow-auto">
        <div className="space-y-7 p-4 pb-10">
          <section aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 p-4`}>
            <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
              <Building2 className="size-4" aria-hidden="true" />
            </span>
            <div className="min-w-0 flex-1">
              <p {...replayMask} className="truncate text-[15px] font-medium text-brand-main-50">
                {getDefaultInstanceName(workspace?.name)}
              </p>
              <p {...replayMask} className="mt-0.5 text-xs text-brand-main-400">
                Org ID <span className="font-mono text-brand-main-300">{orgId || 'none'}</span>
                {' · '}
                Slug <span className="font-mono text-brand-main-300">{currentOrg?.slug || 'none'}</span>
              </p>
            </div>
          </section>

          {tab === 'profile' && (
            <div className="w-full">
              <SettingsCard
                id="profile"
                title="Instance profile"
                info="The name and contact people see for this instance."
                action={
                  <Button
                    className="h-7 mr-4"
                    size="sm"
                    onClick={() => {
                      savePrefs(orgId, prefs)
                      updateOrgMutation.mutate()
                    }}
                    disabled={updateOrgMutation.isPending}
                  >
                    {updateOrgMutation.isPending ? 'Saving…' : 'Save profile'}
                  </Button>
                }
              >
                <SettingsRow label="Instance name" labelFor="general-instance-name">
                  <Input
                    id="general-instance-name"
                    value={instanceName}
                    onChange={(e) => setInstanceName(e.target.value)}
                    placeholder="Instance name"
                    className="h-8 w-64 text-[13px]"
                  />
                </SettingsRow>
                <SettingsRow label="Support contact email" labelFor="general-support-email">
                  <Input
                    id="general-support-email"
                    type="email"
                    value={supportEmail}
                    onChange={(e) => setSupportEmail(e.target.value)}
                    placeholder="support@company.com"
                    className="h-8 w-64 text-[13px]"
                  />
                </SettingsRow>
                <div className="border-t border-[var(--es-edge)] py-2.5">
                  <label htmlFor="general-instance-description" className="block text-[13px] text-brand-main-100">
                    Instance description
                  </label>
                  <Textarea
                    id="general-instance-description"
                    value={prefs.instanceDescription}
                    onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) =>
                      setPrefs((prev) => ({
                        ...prev,
                        instanceDescription: e.target.value,
                      }))
                    }
                    rows={2}
                    placeholder="Short description of this instance"
                    className="mt-2 max-w-3xl text-[13px]"
                  />
                </div>
              </SettingsCard>
            </div>
          )}

          {tab === 'regional' && (
            <div className="w-full">
              <SettingsCard
                id="regional"
                title="Regional"
                info="How times and dates are shown by default."
                action={
                  <Button className="h-7 mr-4" size="sm" onClick={() => handleSaveLocalPrefs('Regional preferences saved')}>
                    Save regional
                  </Button>
                }
              >
                <SettingsRow label="Timezone">
                  <SettingsSelect
                    label="Timezone"
                    value={prefs.timezone}
                    options={TIMEZONE_OPTIONS.map((tz) => ({ value: tz, label: tz }))}
                    onChange={(value) => setPrefs((prev) => ({ ...prev, timezone: value }))}
                  />
                </SettingsRow>
                <SettingsRow label="Date format">
                  <SettingsSelect<DateFormat>
                    label="Date format"
                    value={prefs.dateFormat}
                    options={[
                      { value: 'mdy', label: 'MM/DD/YYYY' },
                      { value: 'dmy', label: 'DD/MM/YYYY' },
                      { value: 'ymd', label: 'YYYY-MM-DD' },
                    ]}
                    onChange={(value) => setPrefs((prev) => ({ ...prev, dateFormat: value }))}
                  />
                </SettingsRow>
                <SettingsRow label="Locale" labelFor="general-locale">
                  <Input
                    id="general-locale"
                    value={prefs.locale}
                    onChange={(e) => setPrefs((prev) => ({ ...prev, locale: e.target.value }))}
                    placeholder="en-US"
                    className="h-8 w-48 text-[13px]"
                  />
                </SettingsRow>
              </SettingsCard>
            </div>
          )}

          {tab === 'interface' && (
            <div className="w-full">
              <SettingsCard
                id="interface"
                title="Interface"
                info="Where the console opens and how dense it is. Density applies as soon as you pick it."
                action={
                  <Button className="h-7 mr-4" size="sm" onClick={() => handleSaveLocalPrefs('Interface defaults saved')}>
                    Save interface
                  </Button>
                }
              >
                <SettingsRow label="Landing page">
                  <SettingsSelect<LandingPage>
                    label="Landing page"
                    value={prefs.landingPage}
                    options={[
                      { value: '/observability/logs', label: 'Observability / Logs' },
                      { value: '/gateway/config', label: 'Gateway / Config' },
                      { value: '/evaluations/datasets', label: 'Evaluations / Datasets' },
                      { value: '/deployments/studio', label: 'Deployments / Studio' },
                      { value: '/settings/general', label: 'Settings / General' },
                    ]}
                    onChange={(value) => setPrefs((prev) => ({ ...prev, landingPage: value }))}
                  />
                </SettingsRow>
                <SettingsRow label="Table page size">
                  <SettingsSelect
                    label="Table page size"
                    value={prefs.tablePageSize}
                    options={['10', '25', '50', '100'].map((size) => ({ value: size, label: size }))}
                    onChange={(value) => setPrefs((prev) => ({ ...prev, tablePageSize: value }))}
                  />
                </SettingsRow>
                <div className="border-t border-[var(--es-edge)] py-2.5">
                  <p className="text-[13px] text-brand-main-100">Layout density</p>
                  <div className="mt-2">
                    <InterfaceDensityCards value={prefs.density} onChange={handleDensityChange} />
                  </div>
                </div>
              </SettingsCard>
            </div>
          )}

          {tab === 'security' && (
            <div className="w-full">
              <SettingsCard
                id="security"
                title="Security"
                info="Baseline sign-in and session behaviour."
                action={
                  <Button className="h-7 mr-4" size="sm" onClick={() => handleSaveLocalPrefs('Security preferences saved')}>
                    Save security
                  </Button>
                }
              >
                <SettingsRow label="Session timeout">
                  <SettingsSelect
                    label="Session timeout"
                    value={prefs.sessionTimeoutMinutes}
                    options={[
                      { value: '15', label: '15 minutes' },
                      { value: '30', label: '30 minutes' },
                      { value: '60', label: '60 minutes' },
                      { value: '120', label: '120 minutes' },
                      { value: '480', label: '8 hours' },
                    ]}
                    onChange={(value) => setPrefs((prev) => ({ ...prev, sessionTimeoutMinutes: value }))}
                  />
                </SettingsRow>
                <SettingsRow
                  label="Enforce MFA for members"
                  detail="Require multi-factor authentication."
                  labelFor="general-enforce-mfa"
                >
                  <Switch
                    id="general-enforce-mfa"
                    checked={prefs.enforceMfa}
                    onCheckedChange={(checked) => setPrefs((prev) => ({ ...prev, enforceMfa: checked }))}
                  />
                </SettingsRow>
              </SettingsCard>
            </div>
          )}

          {tab === 'danger' && (
            <div className="w-full">
              <SettingsCard id="danger" title="Danger zone">
                <SettingsRow
                  label="Export metadata"
                  detail="Download a JSON snapshot of workspace identity, support contact and local preferences."
                >
                  <Button className="h-7" size="sm" variant="outline" onClick={handleExportMetadata}>
                    <Download className="size-3.5" aria-hidden="true" />
                    Export
                  </Button>
                </SettingsRow>
                <SettingsRow
                  label="Archive instance"
                  detail="Freeze writes while keeping audit history and read access available."
                >
                  <Button className="h-7" size="sm" variant="outline" onClick={() => handleDangerAction('Archive instance')}>
                    Archive
                  </Button>
                </SettingsRow>
                <SettingsRow
                  label="Delete instance"
                  detail="Permanently remove instance data and access. This can't be undone."
                >
                  <Button
                    size="sm"
                    variant="outline"
                    className="h-7 text-danger"
                    onClick={() => handleDangerAction('Delete instance')}
                  >
                    Delete
                  </Button>
                </SettingsRow>
              </SettingsCard>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
