/**
 * Start a sandbox with everything it can be given: the page behind "More
 * options" on the start line, and behind "Edit configuration" on a sandbox,
 * which starts another like it.
 *
 * The line at the top is the request, written out; the rows under it are the
 * request, one setting a line. Changing a row changes the line. Nothing
 * exists until Start, and nothing here goes in the address bar: the form
 * holds a secret (the tailnet key).
 *
 * The rules live in create-request.ts; the editors in create-rows.tsx.
 */
import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ArrowUpRight, Copy, Lock, Play } from 'lucide-react'
import { ui } from '@everstack/ui'
import { Button, toast } from '@everstack/ui/components'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { usePermissions } from '@/hooks/auth/use-permissions'
import {
  useCreateSandbox,
  useSandboxCodingAgents,
  useSandboxInstance,
  useSandboxInstances,
  useSandboxMachines,
  useSandboxTemplates,
} from '@/hooks/deployments/use-sandbox'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { cn } from '@/lib/utils'
import type { SandboxCodingAgent, SandboxInstance, SandboxMachineSizeOption, SandboxTemplate } from '@/server/sandbox'
import { CommandBox, copyLine, FAINT, LINE_TOKEN, META } from './command-box'
import { draftName } from './command-line'
import { CenterState } from './console-state'
import {
  buildCreateRequest,
  createParts,
  CUSTOM_IMAGE,
  CUSTOM_SIZE,
  agentMemoryMb,
  findCodingAgent,
  formTemplate,
  hourlyEstimate,
  idleStopWords,
  initialForm,
  keptWhitelistWords,
  knownPlan,
  listedSizes,
  lineNote,
  networkChoice,
  parseGitHubRepo,
  priceWords,
  recreateForm,
  resolveTemplates,
  retentionOptions,
  shellWord,
  sizeId,
  startBlocker,
  validMounts,
  type CreateContext,
  type CreateField,
  type CreateForm,
} from './create-request'
import {
  CodeBody,
  CodingAgentBody,
  CommandsBody,
  ImageBody,
  KeptBody,
  LabelsBody,
  NameBody,
  NetworkBody,
  SizeBody,
  StorageBody,
  TailnetBody,
} from './create-rows'
import type { LineLang } from './line-colors'
import { imageWords, memoryWords, specWords, templateIncludes } from './sandbox-model'
import { Spinner } from './status-line'

const { Popover, PopoverAnchor, PopoverContent, PopoverTrigger, Switch } = ui

const BACK = (
  <Button asChild size="sm" variant="outline">
    <Link to="/deployments/sandboxes">All sandboxes</Link>
  </Button>
)

/**
 * Waits for what the form is built from (the images, the plan, the names in
 * use, the sandbox being copied), so the form opens once, already right,
 * instead of correcting itself as answers arrive.
 */
export function SandboxCreatePage({ recreateFromSandboxId }: { recreateFromSandboxId?: string } = {}) {
  const { can, isLoading: permissionsLoading } = usePermissions()
  const templates = useSandboxTemplates()
  // The same request as the templates, so it is ready when they are.
  const codingAgents = useSandboxCodingAgents()
  const license = useLicenseStatus()
  const existing = useSandboxInstances()
  // The sizes a managed gateway sells this plan. The license cannot say: on
  // a managed gateway its tier is "cloud" for everyone.
  const machines = useSandboxMachines()
  const waitingForSizes = isCloudManaged() && machines.isLoading
  const source = useSandboxInstance(recreateFromSandboxId)
  const waitingForSource = !!recreateFromSandboxId && source.isLoading


  if (!can('resource:create')) {
    return (
      <CenterState icon={<Lock aria-hidden className="size-6" />} title="You cannot start a sandbox here" actions={BACK}>
        Your role in this organization can look at sandboxes but not start one. An owner or admin can.
      </CenterState>
    )
  }

  if (recreateFromSandboxId && !source.data) {
    return (
      <CenterState icon={<Lock aria-hidden className="size-6" />} title="That sandbox could not be read" actions={BACK}>
        There is nothing to copy its settings from. It may have been deleted.
      </CenterState>
    )
  }

  return (
    <SandboxCreateForm
      // Another sandbox to copy is another form.
      key={recreateFromSandboxId ?? 'new'}
      apiTemplates={templates.data}
      codingAgents={codingAgents.data}
      tier={license.data?.license?.tier || 'free'}
      planSizes={machines.data?.sizes}
      billingEnabled={license.data?.license?.sandbox_billing_enabled ?? false}
      taken={(existing.data?.instances ?? []).map((instance) => instance.name ?? '')}
      source={recreateFromSandboxId ? source.data : undefined}
    />
  )
}

// ─── A row ──────────────────────────────────────────────────────────

const ROW =
  'grid h-[42px] grid-cols-[84px_minmax(0,1fr)_auto] items-center gap-3 border-b border-[var(--es-edge)] text-[13.5px]'
const ACTION =
  'rounded-sm text-[12.5px] text-brand-main-200 underline decoration-[var(--es-edge-strong)] decoration-1 underline-offset-[3px] outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function Value({ value, meta, off }: { value: ReactNode; meta?: ReactNode; off?: boolean }) {
  return (
    <span className={cn('flex min-w-0 items-baseline gap-2 whitespace-nowrap', off ? META : 'text-brand-main-50')}>
      <span className="min-w-0 shrink-0 truncate">{value}</span>
      {meta && <small className={cn('min-w-0 truncate text-[12.5px]', FAINT)}>{meta}</small>}
    </span>
  )
}

/** A setting on one line. `children` is what opens under it; without any, the row only says. */
function Row({
  label,
  value,
  meta,
  off,
  action,
  open,
  onOpenChange,
  wide,
  children,
}: {
  label: string
  value: ReactNode
  meta?: ReactNode
  /** Nothing is set: the value reads quieter. */
  off?: boolean
  /** "Change" or "Add". */
  action?: string
  open?: boolean
  onOpenChange?: (open: boolean) => void
  wide?: boolean
  children?: ReactNode
}) {
  if (!children || !action) {
    return (
      <div className={ROW}>
        <span className={FAINT}>{label}</span>
        <Value value={value} meta={meta} off={off} />
      </div>
    )
  }
  return (
    <Popover open={open} onOpenChange={onOpenChange}>
      <PopoverAnchor asChild>
        <div
          className={cn(
            ROW,
            open && 'bg-[linear-gradient(90deg,transparent,var(--es-press)_8%,var(--es-press)_92%,transparent)]',
          )}
        >
          <span className={open ? 'text-brand-main-50' : FAINT}>{label}</span>
          <Value value={value} meta={meta} off={off} />
          <PopoverTrigger asChild>
            <button type="button" aria-label={`${action} ${label.toLowerCase()}`} className={ACTION}>
              {open ? 'Done' : action}
            </button>
          </PopoverTrigger>
        </div>
      </PopoverAnchor>
      <PopoverContent
        align="start"
        alignOffset={96}
        sideOffset={6}
        collisionPadding={12}
        aria-label={label}
        className={cn('max-w-[calc(100vw-2rem)] rounded-xl p-1.5', wide ? 'w-[30rem]' : 'w-[23.75rem]')}
      >
        {children}
      </PopoverContent>
    </Popover>
  )
}

/** A setting that is only on or off. */
function SwitchRow({
  label,
  on,
  meta,
  onChange,
}: {
  label: string
  on: boolean
  meta: ReactNode
  onChange: (on: boolean) => void
}) {
  return (
    <div className={ROW}>
      <span className={FAINT}>{label}</span>
      <Value value={on ? 'On' : 'Off'} meta={meta} off={!on} />
      <Switch aria-label={label} checked={on} onCheckedChange={onChange} />
    </div>
  )
}

const Mono = ({ children }: { children: ReactNode }) => <span className="font-mono">{children}</span>

const more = (count: number) => (count > 0 ? ` +${count}` : '')
const capital = (word: string) => `${word.charAt(0).toUpperCase()}${word.slice(1)}`

// ─── The form ───────────────────────────────────────────────────────

/** The form itself, given everything it is built from. */
export function SandboxCreateForm({
  apiTemplates,
  codingAgents: listedAgents,
  tier,
  planSizes,
  billingEnabled,
  taken,
  source,
}: {
  apiTemplates: SandboxTemplate[] | undefined
  /** The coding agents the gateway lists; none from an older gateway, and then the row is not shown. */
  codingAgents?: SandboxCodingAgent[]
  /** The license tier. A plan on a self-hosted gateway; "cloud", which is no plan, on a managed one. */
  tier: string
  /** The sizes a managed gateway lists for this plan; undefined when it could not say. */
  planSizes?: SandboxMachineSizeOption[]
  /** The plan still has sandbox compute to spend; only asked of a managed gateway. */
  billingEnabled: boolean
  /** Names sandboxes here already have. */
  taken: string[]
  /** The sandbox this one copies, when it copies one. */
  source?: SandboxInstance
}) {
  const navigate = useNavigate()
  const create = useCreateSandbox()
  const { data: featuresSection } = useRuntimeConfigSection('features')
  const managedCloud = useMemo(() => isCloudManaged(), [])
  const sandboxBillingEnabled = !managedCloud || billingEnabled

  const { templates, fromApi } = useMemo(() => resolveTemplates(apiTemplates), [apiTemplates])
  const agents = useMemo(() => listedAgents ?? [], [listedAgents])
  // '' on a managed gateway, where the license names the deployment and not the plan.
  const plan = knownPlan(tier, managedCloud)
  const ttlOptions = useMemo(() => retentionOptions(plan), [plan])
  // A managed gateway sells fixed sizes and lists the ones this plan may
  // start, each with its own disk. If the list did not come, the smallest
  // size of the page's own catalog stands in, and the popover says so; the
  // gateway still checks it against the plan.
  const listed = useMemo(() => listedSizes(planSizes), [planSizes])
  const sizesListed = !managedCloud || listed.length > 0
  const profiles = useMemo(
    () => (managedCloud ? (listed.length > 0 ? listed : SANDBOX_MACHINE_PROFILES.slice(0, 1)) : SANDBOX_MACHINE_PROFILES),
    [managedCloud, listed],
  )
  const context = useMemo<CreateContext>(() => ({ templates, templatesFromApi: fromApi, ttlOptions }), [templates, fromApi, ttlOptions])

  // Made once: the names in use and the plan are settled before this mounts.
  const [picked] = useState(() => draftName(taken))
  const [form, setForm] = useState<CreateForm>(() => {
    const fresh = initialForm({ templates, managedCloud, profiles, ttlOptions, name: picked })
    return source ? recreateForm(fresh, source, agents) : fresh
  })
  const [lang, setLang] = useState<LineLang>('cli')
  const [open, setOpen] = useState<CreateField | null>(null)
  // True from the press until the request settles: two quick presses are one.
  const sending = useRef(false)

  // A plan that changes under the page takes its retention with it. Where
  // there are no choices there is nothing to hold on to: none is sent.
  useEffect(() => {
    if (ttlOptions.length === 0) return
    setForm((current) => (ttlOptions.some((option) => option.value === current.ttl) ? current : { ...current, ttl: ttlOptions[0]!.value }))
  }, [ttlOptions])

  const request = useMemo(() => buildCreateRequest(form, context), [form, context])
  const parts = useMemo(() => createParts(request, context, lang), [request, context, lang])
  const note = lineNote(request, lang)
  const blocker = startBlocker(form, { managedCloud, catalog: profiles })
  const paused = !sandboxBillingEnabled
  const price = priceWords(hourlyEstimate(form, pricing, plan), pricing.currency)
  // From the request, so the sentence is about what Start sends and nothing else.
  const idleStop = idleStopWords(request, context)

  const press = () => {
    if (sending.current) return
    if (paused) {
      return
    }
    if (blocker) {
      toast.error(blocker)
      return
    }
    sending.current = true
    create.mutate(request, {
      onSuccess: (created) => {
        // Replace, so Back from the new sandbox does not land on a spent form.
        void navigate({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: created.id }, replace: true })
      },
      onError: (error) => {
        sending.current = false
        // A plan cap is said on the page with a way to upgrade, not as an error.
        if (isPlanLimitError(error)) return
        toast.error(error instanceof Error ? error.message : 'Failed to create sandbox')
      },
    })
  }

  const row = (field: CreateField) => ({
    open: open === field,
    onOpenChange: (next: boolean) => setOpen((current) => (next ? field : current === field ? null : current)),
  })
  const body = { form, onChange: setForm }
  const done = () => setOpen(null)

  // What each row says.
  const template = formTemplate(form, templates)
  const custom = form.image === CUSTOM_IMAGE
  const agent = findCodingAgent(form.codingAgent, agents)
  const size = sizeId(form, profiles)
  const network = networkChoice(form)
  const repo = parseGitHubRepo(form.gitRepoUrl)
  const mounts = validMounts(form.mounts)
  const labels = form.labels.filter((label) => label.key.trim())
  const ttl = ttlOptions.find((option) => option.value === form.ttl)
  const name = form.name.trim()
  const sourceName = source ? source.name || source.id : ''
  const minutes = Math.round(request.timeoutSeconds! / 60)

  // Rows that only switch, and a plan-fixed retention, have nothing to open.
  const opens = (field: CreateField) => field !== 'ssh' && field !== 'desktop' && (field !== 'kept' || ttlOptions.length > 1)
  const token = (field: CreateField, text: ReactNode) =>
    opens(field) ? (
      <button type="button" className={LINE_TOKEN} data-state={open === field ? 'open' : undefined} onClick={() => setOpen(field)}>
        {text}
      </button>
    ) : (
      text
    )

}
