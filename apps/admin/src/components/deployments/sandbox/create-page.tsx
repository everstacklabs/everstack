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
import {
  resolveSandboxPricing,
  SANDBOX_MACHINE_PROFILES,
} from '@/lib/sandbox-pricing'
import { cn } from '@/lib/utils'
import type {
  SandboxCodingAgent,
  SandboxInstance,
  SandboxMachineSizeOption,
  SandboxTemplate,
} from '@/server/sandbox'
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
import {
  imageWords,
  memoryWords,
  specWords,
  templateIncludes,
} from './sandbox-model'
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
export function SandboxCreatePage({
  recreateFromSandboxId,
}: { recreateFromSandboxId?: string } = {}) {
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

  if (
    permissionsLoading ||
    templates.isLoading ||
    license.isLoading ||
    existing.isLoading ||
    waitingForSizes ||
    waitingForSource
  ) {
    return (
      <CenterState
        icon={<Spinner className="size-5" />}
        title="Getting things ready"
      />
    )
  }

  if (!can('resource:create')) {
    return (
      <CenterState
        icon={<Lock aria-hidden className="size-6" />}
        title="You cannot start a sandbox here"
        actions={BACK}
      >
        Your role in this organization can look at sandboxes but not start one.
        An owner or admin can.
      </CenterState>
    )
  }

  if (recreateFromSandboxId && !source.data) {
    return (
      <CenterState
        icon={<Lock aria-hidden className="size-6" />}
        title="That sandbox could not be read"
        actions={BACK}
      >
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
      taken={(existing.data?.instances ?? []).map(
        (instance) => instance.name ?? '',
      )}
      source={recreateFromSandboxId ? source.data : undefined}
    />
  )
}

// ─── A row ──────────────────────────────────────────────────────────

const ROW =
  'grid min-h-[42px] grid-cols-[84px_minmax(0,1fr)_auto] items-center gap-3 border-b max-sm:grid-cols-[minmax(0,1fr)_auto] max-sm:gap-y-1 max-sm:py-2 border-[var(--es-edge)] text-[13.5px]'
const ACTION =
  'rounded-sm text-[12.5px] text-brand-main-200 underline decoration-[var(--es-edge-strong)] decoration-1 underline-offset-[3px] outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function Value({
  value,
  meta,
  off,
}: {
  value: ReactNode
  meta?: ReactNode
  off?: boolean
}) {
  return (
    <span
      className={cn(
        'flex min-w-0 items-baseline gap-2 max-sm:col-span-full max-sm:col-start-1 max-sm:row-start-2 max-sm:flex-wrap max-sm:gap-y-0.5',
        off ? META : 'text-brand-main-50',
      )}
    >
      <span className="min-w-0 wrap-anywhere sm:truncate">{value}</span>
      {meta && (
        <small className={cn('min-w-0 text-[12.5px] wrap-anywhere sm:truncate', FAINT)}>
          {meta}
        </small>
      )}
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
            open &&
              'bg-[linear-gradient(90deg,transparent,var(--es-press)_8%,var(--es-press)_92%,transparent)]',
          )}
        >
          <span className={open ? 'text-brand-main-50' : FAINT}>{label}</span>
          <Value value={value} meta={meta} off={off} />
          <PopoverTrigger asChild>
            <button
              type="button"
              aria-label={`${action} ${label.toLowerCase()}`}
              className={ACTION}
            >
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
        className={cn(
          'max-w-[calc(100vw-2rem)] rounded-xl p-1.5',
          wide ? 'w-[30rem]' : 'w-[23.75rem]',
        )}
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

const Mono = ({ children }: { children: ReactNode }) => (
  <span className="font-mono">{children}</span>
)

const more = (count: number) => (count > 0 ? ` +${count}` : '')
const capital = (word: string) =>
  `${word.charAt(0).toUpperCase()}${word.slice(1)}`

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

  const { templates, fromApi } = useMemo(
    () => resolveTemplates(apiTemplates),
    [apiTemplates],
  )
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
    () =>
      managedCloud
        ? listed.length > 0
          ? listed
          : SANDBOX_MACHINE_PROFILES.slice(0, 1)
        : SANDBOX_MACHINE_PROFILES,
    [managedCloud, listed],
  )
  const pricing = useMemo(
    () => resolveSandboxPricing(featuresSection?.config),
    [featuresSection?.config],
  )
  const context = useMemo<CreateContext>(
    () => ({ templates, templatesFromApi: fromApi, ttlOptions }),
    [templates, fromApi, ttlOptions],
  )

  // Made once: the names in use and the plan are settled before this mounts.
  const [picked] = useState(() => draftName(taken))
  const [form, setForm] = useState<CreateForm>(() => {
    const fresh = initialForm({
      templates,
      managedCloud,
      profiles,
      ttlOptions,
      name: picked,
    })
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
    setForm((current) =>
      ttlOptions.some((option) => option.value === current.ttl)
        ? current
        : { ...current, ttl: ttlOptions[0]!.value },
    )
  }, [ttlOptions])

  const request = useMemo(
    () => buildCreateRequest(form, context),
    [form, context],
  )
  const parts = useMemo(
    () => createParts(request, context, lang),
    [request, context, lang],
  )
  const note = lineNote(request, lang)
  const blocker = startBlocker(form, { managedCloud, catalog: profiles })
  const paused = !sandboxBillingEnabled
  const price = priceWords(
    hourlyEstimate(form, pricing, plan),
    pricing.currency,
  )
  // From the request, so the sentence is about what Start sends and nothing else.
  const idleStop = idleStopWords(request, context)

  const press = () => {
    if (sending.current) return
    if (paused) {
      toast.error(
        "You have used this month's included sandbox hours. Add credit to keep running.",
      )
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
        void navigate({
          to: '/deployments/sandboxes/$sandboxId',
          params: { sandboxId: created.id },
          replace: true,
        })
      },
      onError: (error) => {
        sending.current = false
        // A plan cap is said on the page with a way to upgrade, not as an error.
        if (isPlanLimitError(error)) return
        toast.error(
          error instanceof Error ? error.message : 'Failed to create sandbox',
        )
      },
    })
  }

  const row = (field: CreateField) => ({
    open: open === field,
    onOpenChange: (next: boolean) =>
      setOpen((current) => (next ? field : current === field ? null : current)),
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
  const opens = (field: CreateField) =>
    field !== 'ssh' &&
    field !== 'desktop' &&
    (field !== 'kept' || ttlOptions.length > 1)
  const token = (field: CreateField, text: ReactNode) =>
    opens(field) ? (
      <button
        type="button"
        className={LINE_TOKEN}
        data-state={open === field ? 'open' : undefined}
        onClick={() => setOpen(field)}
      >
        {text}
      </button>
    ) : (
      text
    )

  return (
    <div className="flex h-full w-full flex-col">
      <div className="min-h-0 flex-1 overflow-auto bg-[var(--term-bg)]">
        <div className="flex min-h-full max-w-[70rem] flex-col px-6 pt-8 sm:px-12">
          <h1 className="font-head text-[22px] font-semibold leading-7 tracking-tight text-brand-main-50">
            {source ? `Recreate ${sourceName}` : 'Start a sandbox'}
          </h1>
          <p className={cn('mt-1.5 text-sm leading-[21px]', META)}>
            {source
              ? `A new sandbox with its settings. Change a row and the line follows. ${sourceName} keeps running until you stop or delete it.`
              : 'Everything it starts with. Change a row and the line follows.'}
          </p>

          {paused && (
            <div className="mt-5 flex max-w-[65rem] flex-wrap items-center justify-between gap-3 rounded-md border border-warning-border bg-warning-surface px-3.5 py-3">
              <div className="min-w-0 text-sm">
                <b className="block font-medium text-brand-main-50">
                  Sandbox compute is paused
                </b>
                <span className="text-brand-main-300">
                  This month's included sandbox hours are used up. Add credit to
                  keep running.
                </span>
              </div>
              <Button
                variant="outline"
                onClick={() =>
                  window.open(getCloudBillingUrl(), '_blank', 'noopener')
                }
              >
                Open Billing
                <ArrowUpRight aria-hidden className="size-3.5" />
              </Button>
            </div>
          )}

          <CommandBox
            className="mt-5 max-w-[65rem]"
            codeClassName={cn(
              'py-4',
              lang !== 'cli' &&
                'max-h-[13.5rem] overflow-y-auto text-[13.5px] leading-6',
            )}
            lang={lang}
            onLangChange={setLang}
            parts={parts}
            token={token}
            note={note || undefined}
          />

          <div className="mt-5 grid max-w-[65rem] gap-x-12 md:grid-cols-2">
            <div>
              <Row
                label="Name"
                value={name ? <Mono>{name}</Mono> : 'Named for you'}
                meta={
                  source
                    ? `${sourceName} stays as it is`
                    : name === picked
                      ? 'picked for you'
                      : name
                        ? undefined
                        : 'the gateway picks one'
                }
                off={!name}
                action="Change"
                {...row('name')}
              >
                <NameBody {...body} onDone={done} />
              </Row>
              <Row
                label="Image"
                value={
                  custom
                    ? imageWords(form.customImage).name || 'Custom image'
                    : (template?.name ?? form.image)
                }
                meta={
                  custom ? (
                    <Mono>{form.customImage.trim() || 'not named yet'}</Mono>
                  ) : (
                    templateIncludes(template?.slug) || template?.description
                  )
                }
                action="Change"
                {...row('image')}
              >
                <ImageBody
                  {...body}
                  templates={templates}
                  managedCloud={managedCloud}
                />
              </Row>
              {agents.length > 0 && (
                <Row
                  label="Coding agent"
                  value={agent?.name ?? 'None'}
                  meta={
                    !agent ? (
                      'plain shell'
                    ) : agentMemoryMb(agent) > form.memoryMb ? (
                      <span className="text-warning">{`needs ${memoryWords(agentMemoryMb(agent))}`}</span>
                    ) : (
                      'starts in the first terminal'
                    )
                  }
                  off={!agent}
                  action={agent ? 'Change' : 'Add'}
                  {...row('agent')}
                >
                  <CodingAgentBody {...body} agents={agents} />
                </Row>
              )}
              <Row
                label="Size"
                value={size === CUSTOM_SIZE ? 'Custom' : size}
                meta={`${specWords(form)}, ${memoryWords(form.diskMb)} disk`}
                action="Change"
                {...row('size')}
              >
                <SizeBody
                  {...body}
                  profiles={profiles}
                  managedCloud={managedCloud}
                  listed={sizesListed}
                  price={(profile) =>
                    priceWords(
                      hourlyEstimate(profile, pricing, plan),
                      pricing.currency,
                    )
                  }
                />
              </Row>
              <Row
                label="Network"
                value={
                  network === 'allow'
                    ? 'Full outbound access'
                    : network === 'whitelist'
                      ? 'Allow-listed hosts'
                      : 'No internet'
                }
                meta={
                  network === 'allow' ? (
                    'any host on the internet'
                  ) : network === 'whitelist' ? (
                    keptWhitelistWords(form, sourceName)
                  ) : request.networkAllowCidrs ? (
                    <>
                      except <Mono>{request.networkAllowCidrs[0]}</Mono>
                      {more(request.networkAllowCidrs.length - 1)}
                    </>
                  ) : (
                    'loopback and DNS only'
                  )
                }
                action="Change"
                {...row('network')}
              >
                <NetworkBody {...body} sourceName={sourceName} />
              </Row>
              <Row
                label="Code"
                value={
                  form.gitRepoUrl.trim() ? (
                    <Mono>{repo?.fullName ?? form.gitRepoUrl.trim()}</Mono>
                  ) : (
                    'None'
                  )
                }
                meta={
                  form.gitRepoUrl.trim()
                    ? form.gitBranch.trim()
                      ? `branch ${form.gitBranch.trim()}`
                      : 'default branch'
                    : 'clone a GitHub repository'
                }
                off={!form.gitRepoUrl.trim()}
                action={form.gitRepoUrl.trim() ? 'Change' : 'Add'}
                {...row('code')}
              >
                <CodeBody {...body} />
              </Row>
              <Row
                label="Storage"
                value={
                  mounts[0] ? (
                    <Mono>{`${mounts[0].type}://${mounts[0].bucket.trim()}`}</Mono>
                  ) : (
                    'None'
                  )
                }
                meta={
                  mounts[0]
                    ? `at ${mounts[0].mountPath.trim()}${mounts[0].readOnly ? ', read-only' : ''}${more(mounts.length - 1)}`
                    : form.mounts.length > 0
                      ? 'a mount needs a bucket and a path'
                      : 'mount a bucket'
                }
                off={!mounts[0]}
                action={form.mounts.length > 0 ? 'Change' : 'Add'}
                wide
                {...row('storage')}
              >
                <StorageBody {...body} />
              </Row>
            </div>

            <div>
              <SwitchRow
                label="SSH"
                on={form.sshEnabled}
                meta={
                  form.sshEnabled ? (
                    <Mono>{`evs sandbox ssh ${name ? shellWord(name) : '<name>'}`}</Mono>
                  ) : (
                    'from your own terminal'
                  )
                }
                onChange={(sshEnabled) => setForm({ ...form, sshEnabled })}
              />
              <SwitchRow
                label="Desktop"
                on={form.computerUse}
                meta="open a private desktop in Console and share control with automation"
                onChange={(computerUse) => setForm({ ...form, computerUse })}
              />
              <Row
                label="Tailnet"
                value={
                  request.tailscaleAuthKey ? 'Joins at start' : 'Not joined'
                }
                meta={
                  request.tailscaleAuthKey
                    ? 'auth key set'
                    : 'needs a Tailscale auth key'
                }
                off={!request.tailscaleAuthKey}
                action={request.tailscaleAuthKey ? 'Change' : 'Add'}
                {...row('tailnet')}
              >
                <TailnetBody {...body} onDone={done} />
              </Row>
              <Row
                label="Commands"
                value={
                  request.timeoutSeconds! % 60 === 0
                    ? `Time out after ${minutes} min`
                    : `Time out after ${request.timeoutSeconds} s`
                }
                meta="each command"
                action="Change"
                {...row('commands')}
              >
                <CommandsBody {...body} />
              </Row>
              <Row
                label="Labels"
                value={
                  labels[0] ? (
                    <Mono>{`${labels[0].key.trim()}=${labels[0].value}`}</Mono>
                  ) : (
                    'None'
                  )
                }
                meta={
                  labels[0]
                    ? more(labels.length - 1).trim() || undefined
                    : 'key and value tags'
                }
                off={!labels[0]}
                action={labels[0] ? 'Change' : 'Add'}
                {...row('labels')}
              >
                <LabelsBody {...body} />
              </Row>
              <Row
                label="Kept for"
                value={
                  ttl
                    ? ttl.seconds === -1
                      ? ttl.label
                      : `${ttl.label} idle`
                    : 'The plan default'
                }
                meta={
                  // No plan name where the plan is not known: the gateway applies its own.
                  ttlOptions.length === 0
                    ? 'applied by the gateway'
                    : ttlOptions.length > 1
                      ? `${capital(plan)} plan`
                      : `fixed on the ${capital(plan)} plan`
                }
                action={ttlOptions.length > 1 ? 'Change' : undefined}
                {...row('kept')}
              >
                <KeptBody {...body} options={ttlOptions} />
              </Row>
            </div>
          </div>

          <PlanLimitNotice
            error={create.error}
            className="mt-5 max-w-[65rem]"
          />

          {/* Start stays in reach however tall the form or short the window. */}
          <div className="sticky bottom-0 flex flex-wrap items-center gap-x-3.5 gap-y-2 bg-[var(--term-bg)] pb-7 pt-6">
            <Button
              disabled={create.isPending || paused || !!blocker}
              onClick={press}
              className="max-w-full"
            >
              {create.isPending ? (
                <Spinner />
              ) : (
                <Play aria-hidden className="size-3.5" />
              )}
              <span className="truncate">
                {create.isPending
                  ? 'Starting'
                  : name
                    ? `Start ${name}`
                    : 'Start'}
              </span>
            </Button>
            <Button
              variant="transparent"
              className="text-brand-main-300"
              onClick={() => copyLine(parts, lang)}
            >
              <Copy aria-hidden className="size-3.5" />
              Copy
            </Button>
            <p className={cn('text-[13px]', META)}>
              {blocker ? (
                <span className="text-warning">{blocker}</span>
              ) : (
                <>
                  {price && (
                    <>
                      About{' '}
                      <b className="font-medium text-brand-main-50">
                        {price} an hour
                      </b>{' '}
                      while it runs, before any included hours.{' '}
                    </>
                  )}
                  {idleStop}
                </>
              )}
            </p>
          </div>
        </div>
      </div>
    </div>
  )
}
