/**
 * The full create page, without the page: the values it holds, the request
 * Start sends for them, and the same request written as the evs command and
 * the Node, Python and Go calls.
 *
 * Pure functions only. The lines are written from the request, never from
 * the form, so what is shown, what is copied and what is sent cannot drift.
 * Secrets are the one exception: a line names the environment variable to
 * read, never the value typed here.
 */
import type {
  CreateSandboxParams,
  SandboxCodingAgent,
  SandboxInstance,
  SandboxMachineSizeOption,
  SandboxStorageMount,
  SandboxTemplate,
} from '@/server/sandbox'
import {
  DEFAULT_TEMPLATE,
  defaultSize,
  GO_OPEN,
  NODE_IMPORT,
  PYTHON_OPEN,
} from './command-line'
import { memoryWords } from './sandbox-model'

// ─── What can be chosen ─────────────────────────────────────────────

/**
 * The plan as this page may speak of it, or '' when it does not know it.
 *
 * A managed gateway answers "cloud" for every tenant: the name of the
 * deployment, not of a plan. Read as a plan it matches none, and everything
 * derived from it falls back to Free (one size, one day). So there the plan
 * is unknown: the sizes come from the gateway's own list, which is limited to
 * the real plan, and the retention is left to the gateway.
 */
export function knownPlan(
  tier: string | undefined,
  managedCloud: boolean,
): string {
  const value = (tier ?? '').trim().toLowerCase()
  return managedCloud || value === 'cloud' ? '' : value
}

/** How long an idle sandbox is kept. `seconds` is what the API takes; -1 is forever. */
export interface TtlOption {
  value: string
  label: string
  seconds: number
}

const DAY = 24 * 60 * 60

/** What a plan offers. One option means the plan fixes it. */
export function getTtlOptionsForTier(tier: string): TtlOption[] {
  switch (tier) {
    case 'pro':
      return [
        { value: '30d', label: '30 days', seconds: 30 * DAY },
        { value: 'never', label: 'No expiration', seconds: -1 },
      ]
    case 'enterprise':
      return [{ value: 'never', label: 'No expiration', seconds: -1 }]
    case 'basic':
      return [{ value: '7d', label: '7 days', seconds: 7 * DAY }]
    default:
      return [{ value: '1d', label: '1 day', seconds: DAY }]
  }
}

const fallback = (
  slug: string,
  name: string,
  description: string,
  image: string,
  big = false,
): SandboxTemplate => ({
  id: `tpl_${slug}`,
  name,
  slug,
  description,
  icon: '',
  iconColor: '',
  image: `ghcr.io/everstacklabs/sandbox:${image}`,
  cpuLimit: big ? 2 : 1,
  memoryMb: big ? 1024 : 512,
  diskMb: big ? 2048 : 1024,
  timeoutSeconds: big ? 600 : 300,
  networkMode: 'allow',
  workDir: '/workspace',
})

/** The retention choices of a plan. None for a plan this page does not know: it sends none, and the gateway applies its own. */
export function retentionOptions(plan: string): TtlOption[] {
  return plan ? getTtlOptionsForTier(plan) : []
}

/**
 * The sizes a managed gateway lists for this plan, as the page's sizes. Each
 * is taken whole, CPU, memory and disk as listed, because that tuple is what
 * the gateway sells and checks a request against; a size with a figure
 * missing is not one that can be sent.
 */
export function listedSizes(
  sizes: SandboxMachineSizeOption[] | undefined,
): SandboxMachineProfile[] {
  return (sizes ?? [])
    .filter(
      (size) => size.id && size.cpu > 0 && size.memoryMb > 0 && size.diskMb > 0,
    )
    .map((size) => ({
      id: size.id,
      label: size.id,
      cpu: size.cpu,
      memoryMb: size.memoryMb,
      diskMb: size.diskMb,
    }))
}

/**
 * The images offered when the gateway lists none (an older gateway, say).
 * Mirrors the server's catalog in internal/sandbox/templates.go.
 */
export const FALLBACK_TEMPLATES: SandboxTemplate[] = [
  fallback('node', 'Node.js', 'JavaScript/TypeScript runtime', 'node'),
  fallback('deno', 'Deno', 'Secure TypeScript runtime', 'deno'),
  fallback('python', 'Python', 'Python 3 with pip', 'python'),
  fallback('rust', 'Rust', 'Rust with cargo', 'rust', true),
  fallback('go', 'Go', 'Go with modules', 'go', true),
  fallback(
    'ubuntu',
    'Ubuntu',
    'General-purpose Linux with Node.js and Python',
    'fullstack',
  ),
]

/**
 * The images to offer. `fromApi` decides what is sent: a template id only
 * means something to a gateway that listed it; otherwise the image goes.
 */
export function resolveTemplates(api: SandboxTemplate[] | undefined): {
  templates: SandboxTemplate[]
  fromApi: boolean
} {
  return api && api.length > 0
    ? { templates: api, fromApi: true }
    : { templates: FALLBACK_TEMPLATES, fromApi: false }
}

/** The `image` value that means "an image I name myself". */
export const CUSTOM_IMAGE = 'custom'
/** The size that is none of the offered ones. */
export const CUSTOM_SIZE = 'custom'

/**
 * The sizes a custom sandbox may ask for. The tops are the gateway's: its
 * create handler keeps the template's CPU for anything over 8 and its memory
 * for anything over 8192 MB (internal/api/grpc/agents/v1/agents_sandbox_connect.go,
 * the "Override template defaults" block), so a larger figure here would be a
 * size the sandbox does not get.
 */
export const CPU_RANGE = { min: 0.5, max: 8, step: 0.5 }
export const MEMORY_RANGE = { min: 128, max: 8192, step: 64 }
export const DISK_RANGE = { min: 256, max: 1048576, step: 256 }
export const TIMEOUT_RANGE = { min: 30, max: 3600 }
export const DEFAULT_TIMEOUT_SECONDS = 300
/** The most private ranges the gateway lets through a blocked network. */
export const MAX_ALLOW_CIDRS = 10

export function clamp(value: number, min: number, max: number): number {
  if (!Number.isFinite(value)) return min
  return Math.max(min, Math.min(max, value))
}

export const STORAGE_MOUNT_TYPES = [
  { value: 's3', label: 'Amazon S3' },
  { value: 'r2', label: 'Cloudflare R2' },
  { value: 'gcs', label: 'Google Cloud Storage' },
  { value: 'azure', label: 'Azure Blob' },
] as const

export function emptyMount(): SandboxStorageMount {
  return {
    type: 's3',
    bucket: '',
    mountPath: '',
    endpoint: '',
    subpath: '',
    readOnly: false,
  }
}

/** Only S3 and R2 take another endpoint. */
export const mountTakesEndpoint = (type: string) =>
  type === 'r2' || type === 's3'
/** Azure calls its bucket a container. */
export const bucketWord = (type: string) =>
  type === 'azure' ? 'Container' : 'Bucket'

/** `owner/repo` or `https://github.com/owner/repo`, taken apart. */
export function parseGitHubRepo(
  value: string,
): { owner: string; repo: string; fullName: string } | null {
  const raw = value.trim()
  if (!raw) return null
  const prefix = 'https://github.com/'
  const path = (raw.startsWith(prefix) ? raw.slice(prefix.length) : raw)
    .replace(/\.git$/, '')
    .replace(/^\/+|\/+$/g, '')
  const [owner, repo] = path.split('/')
  if (!owner || !repo) return null
  return { owner, repo, fullName: `${owner}/${repo}` }
}

/** A rough IPv4/prefix shape; the gateway checks it properly. */
export function isLikelyCidr(value: string): boolean {
  return /^(\d{1,3}\.){3}\d{1,3}\/\d{1,2}$/.test(value.trim())
}

/** `cidrs` with `input` added, if it looks like one, is new and there is room. */
export function addCidr(cidrs: string[], input: string): string[] {
  const cidr = input.trim()
  return isLikelyCidr(cidr) &&
    !cidrs.includes(cidr) &&
    cidrs.length < MAX_ALLOW_CIDRS
    ? [...cidrs, cidr]
    : cidrs
}

export interface Label {
  key: string
  value: string
}

/** `labels` with one more; a label needs a key. */
export function addLabel(labels: Label[], key: string, value: string): Label[] {
  return key.trim() ? [...labels, { key: key.trim(), value }] : labels
}

// ─── The form ───────────────────────────────────────────────────────

export interface CreateForm {
  name: string
  /** A template's id, or CUSTOM_IMAGE. */
  image: string
  customImage: string
  /** A listed coding agent's id, started in the first terminal; '' for a plain shell. */
  codingAgent: string
  cpu: number
  memoryMb: number
  diskMb: number
  /** How long one command may run. */
  timeoutSeconds: number
  /**
   * allow or deny, or whitelist when a copied sandbox was on it. The create
   * call has no field for a host list, so this page never offers to write one.
   */
  networkMode: string
  /**
   * The sandbox being copied allows only listed hosts. Its mode can be kept,
   * so the copy is no more open than the original, but not edited.
   */
  keptWhitelist: boolean
  /** Blocks all egress whatever the mode; the only state private ranges apply in. */
  networkBlockAll: boolean
  allowCidrs: string[]
  /** A TtlOption's value. */
  ttl: string
  sshEnabled: boolean
  computerUse: boolean
  /** A secret: sent on Start, never shown, copied or put in the address bar. */
  tailscaleAuthKey: string
  labels: Label[]
  /** As text, the way a picker holds it; "" for none. */
  gitInstallationId: string
  gitRepoUrl: string
  gitBranch: string
  mounts: SandboxStorageMount[]
}

/** What the form's choices are read against. */
export interface CreateContext {
  templates: SandboxTemplate[]
  /** The gateway listed the templates, so their ids can be sent. */
  templatesFromApi: boolean
  ttlOptions: TtlOption[]
}

export function formTemplate(
  form: Pick<CreateForm, 'image'>,
  templates: SandboxTemplate[],
): SandboxTemplate | undefined {
  if (form.image === CUSTOM_IMAGE) return undefined
  return templates.find(
    (template) => template.id === form.image || template.slug === form.image,
  )
}

/**
 * The form with a template picked. The template brings its command timeout
 * and network rule; where the gateway takes any size it brings that too. A
 * managed gateway sells fixed sizes, so there the size is left alone.
 */
export function applyTemplate(
  form: CreateForm,
  template: SandboxTemplate,
  managedCloud: boolean,
): CreateForm {
  return {
    ...form,
    image: template.id,
    ...(managedCloud
      ? {}
      : {
          cpu: template.cpuLimit || 1,
          memoryMb: template.memoryMb || 512,
          diskMb: template.diskMb || 1024,
        }),
    timeoutSeconds: template.timeoutSeconds || DEFAULT_TIMEOUT_SECONDS,
    networkMode: template.networkMode || 'deny',
  }
}

/** The page as it opens: Ubuntu, a sensible size, the plan's retention, a name. */
export function initialForm(opts: {
  templates: SandboxTemplate[]
  managedCloud: boolean
  /** The sizes this plan may start. */
  profiles: SandboxMachineProfile[]
  ttlOptions: TtlOption[]
  name: string
}): CreateForm {
  const size = defaultSize(opts.profiles)
  const blank: CreateForm = {
    name: opts.name,
    image: CUSTOM_IMAGE,
    customImage: '',
    codingAgent: '',
    cpu: size?.cpu ?? 1,
    memoryMb: size?.memoryMb ?? 512,
    diskMb: size?.diskMb ?? 1024,
    timeoutSeconds: DEFAULT_TIMEOUT_SECONDS,
    networkMode: 'allow',
    keptWhitelist: false,
    networkBlockAll: false,
    allowCidrs: [],
    ttl: opts.ttlOptions[0]?.value ?? '1d',
    sshEnabled: false,
    computerUse: false,
    tailscaleAuthKey: '',
    labels: [],
    gitInstallationId: '',
    gitRepoUrl: '',
    gitBranch: '',
    mounts: [],
  }
  const template =
    opts.templates.find((item) => item.slug === DEFAULT_TEMPLATE) ??
    opts.templates[0]
  return template ? applyTemplate(blank, template, opts.managedCloud) : blank
}

type Config = Record<string, unknown>
const number = (config: Config, ...keys: string[]) =>
  keys.map((key) => config[key]).find((v): v is number => typeof v === 'number')
const text = (config: Config, ...keys: string[]) =>
  keys.map((key) => config[key]).find((v): v is string => typeof v === 'string')
const flag = (config: Config, ...keys: string[]) =>
  keys
    .map((key) => config[key])
    .find((v): v is boolean => typeof v === 'boolean')
const texts = (config: Config, ...keys: string[]) =>
  keys
    .map((key) => config[key])
    .find(
      (v): v is string[] =>
        Array.isArray(v) && v.every((item) => typeof item === 'string'),
    )

/** The listed coding agent with this id, if there is one. The gateway reads ids without case or spaces. */
export function findCodingAgent(
  id: string,
  agents: SandboxCodingAgent[],
): SandboxCodingAgent | undefined {
  const wanted = id.trim().toLowerCase()
  return wanted
    ? agents.find((agent) => agent.id.toLowerCase() === wanted)
    : undefined
}

/** The memory an agent asks for, in MB, or 0 when it does not say. Protobuf JSON sends an int64 as a string. */
export function agentMemoryMb(
  agent: Pick<SandboxCodingAgent, 'recommendedMemoryMb'> | undefined,
): number {
  const mb = Number(agent?.recommendedMemoryMb ?? 0)
  return Number.isFinite(mb) && mb > 0 ? mb : 0
}

/**
 * A sentence when the agent needs more memory than the size gives, or ''.
 * Only a warning: Start still works, and the size is left as chosen.
 */
export function agentMemoryWarning(
  agent: SandboxCodingAgent | undefined,
  memoryMb: number,
): string {
  const needs = agentMemoryMb(agent)
  if (!agent || needs <= memoryMb) return ''
  return `${agent.name} needs about ${unbroken(memoryWords(needs))} of memory; this size has ${unbroken(memoryWords(memoryMb))}.`
}

/** "512 MB" with a no-break space, so a narrow popover never ends a line on the number. */
const unbroken = (words: string) => words.replace(' ', '\u00a0')

/**
 * The form filled from a sandbox that exists, to start another like it. Its
 * image comes across as a custom image, since that is the one thing known to
 * be what it runs. Labels, mounts, the tailnet key and retention are not
 * copied: the first three are not returned, the last belongs to the plan.
 * Its coding agent comes across only if this gateway still lists it, since an
 * id it does not know would be refused.
 */
export function recreateForm(
  form: CreateForm,
  source: Pick<
    SandboxInstance,
    'image' | 'name' | 'config' | 'sshEnabled' | 'gitRepoUrl' | 'gitBranch'
  >,
  codingAgents: SandboxCodingAgent[] = [],
): CreateForm {
  const config = (source.config ?? {}) as Config
  const next = { ...form }
  const image = source.image || text(config, 'image') || ''
  if (image) {
    next.image = CUSTOM_IMAGE
    next.customImage = image
  }
  if (source.name) next.name = `${source.name} (edited)`
  const positive = (value: number | undefined) =>
    value && value > 0 ? value : undefined
  // Within what the gateway honours, so the page never shows a size it will not give.
  next.cpu = clamp(
    positive(number(config, 'cpu_limit', 'cpuLimit')) ?? next.cpu,
    CPU_RANGE.min,
    CPU_RANGE.max,
  )
  next.memoryMb = clamp(
    positive(number(config, 'memory_mb', 'memoryMb')) ?? next.memoryMb,
    MEMORY_RANGE.min,
    MEMORY_RANGE.max,
  )
  next.diskMb = clamp(
    positive(number(config, 'disk_mb', 'diskMb')) ?? next.diskMb,
    DISK_RANGE.min,
    DISK_RANGE.max,
  )
  next.timeoutSeconds =
    positive(number(config, 'timeout_seconds', 'timeoutSeconds')) ??
    next.timeoutSeconds
  next.networkMode =
    text(config, 'network_mode', 'networkMode') || next.networkMode
  // Its hosts are not read: there is nowhere in the create call to put them.
  next.keptWhitelist = next.networkMode === 'whitelist'
  if (source.sshEnabled != null) next.sshEnabled = !!source.sshEnabled
  // A sandbox on deny has no network interface at all, so a block-all rule or
  // ranges recorded beside it never did anything. Carrying them would give
  // the copy an interface the original does not have.
  if (next.networkMode !== 'deny') {
    next.networkBlockAll =
      flag(config, 'network_block_all', 'networkBlockAll') ??
      next.networkBlockAll
    const cidrs = texts(config, 'network_allow_cidrs', 'networkAllowCidrs')
    if (cidrs && cidrs.length > 0) next.allowCidrs = cidrs
  }
  next.computerUse =
    flag(config, 'computer_use', 'computerUse') ?? next.computerUse
  next.gitRepoUrl =
    text(config, 'git_repo_url', 'gitRepoUrl') ||
    source.gitRepoUrl ||
    next.gitRepoUrl
  next.gitBranch =
    text(config, 'git_branch', 'gitBranch') ||
    source.gitBranch ||
    next.gitBranch
  const installation = positive(
    number(config, 'git_installation_id', 'gitInstallationId'),
  )
  if (installation) next.gitInstallationId = String(installation)
  const agent = findCodingAgent(
    text(config, 'coding_agent', 'codingAgent') ?? '',
    codingAgents,
  )
  if (agent) next.codingAgent = agent.id
  return next
}

// ─── Reading the form ───────────────────────────────────────────────

/**
 * The network choices. The page offers the open internet or none; allow-listed
 * hosts is only there for a copy of a sandbox that was on it.
 */
export type NetworkChoice = 'allow' | 'whitelist' | 'none'

/**
 * Which choice the form is on. Blocking all egress overrides the mode at the
 * gateway, so it reads as no internet whatever the mode underneath says.
 */
export function networkChoice(
  form: Pick<CreateForm, 'networkMode' | 'networkBlockAll'>,
): NetworkChoice {
  if (form.networkBlockAll) return 'none'
  return form.networkMode === 'allow'
    ? 'allow'
    : form.networkMode === 'whitelist'
      ? 'whitelist'
      : 'none'
}

/**
 * The form on another network choice. No internet is the deny mode; it only
 * becomes "block all egress" while private ranges are let through, because
 * that is the only state the gateway accepts ranges in. What is sent for the
 * two together is sentNetworkMode's to say.
 */
export function chooseNetwork(
  form: CreateForm,
  choice: NetworkChoice,
): CreateForm {
  // Allow-listed hosts can be gone back to, never started on.
  if (choice === 'whitelist' && !form.keptWhitelist) return form
  if (choice === 'none')
    return {
      ...form,
      networkMode: 'deny',
      networkBlockAll: form.allowCidrs.length > 0,
    }
  return { ...form, networkMode: choice, networkBlockAll: false }
}

/**
 * Where an allow-listed network came from. The row has room for where; the
 * choice in the popover (`full`) also says that the list stays behind: the
 * copy is on the mode, without the hosts.
 */
export function keptWhitelistWords(
  form: Pick<CreateForm, 'keptWhitelist'>,
  sourceName?: string,
  full = false,
): string {
  if (!form.keptWhitelist) return 'set by the image'
  const from = `kept from ${sourceName || 'the sandbox you are copying'}`
  return full ? `${from}; its host list is not copied` : from
}

/** The form with its private ranges replaced, while on no internet. */
export function setAllowCidrs(
  form: CreateForm,
  allowCidrs: string[],
): CreateForm {
  return { ...form, allowCidrs, networkBlockAll: allowCidrs.length > 0 }
}

/** The offered size the form is on, or CUSTOM_SIZE. */
export function sizeId(
  form: Pick<CreateForm, 'cpu' | 'memoryMb' | 'diskMb'>,
  profiles: SandboxMachineProfile[],
): string {
  return (
    profiles.find(
      (item) =>
        item.cpu === form.cpu &&
        item.memoryMb === form.memoryMb &&
        item.diskMb === form.diskMb,
    )?.id ?? CUSTOM_SIZE
  )
}

/** Mounts that will be attached: a mount needs its bucket and where to put it. */
export function validMounts(
  mounts: SandboxStorageMount[],
): SandboxStorageMount[] {
  return mounts.filter(
    (mount) =>
      mount.bucket.trim().length > 0 && mount.mountPath.trim().length > 0,
  )
}

/**
 * Why Start cannot be pressed, in words for the page, or '' when it can.
 * `managedCloud` gateways only start the sizes they sell.
 */
export function startBlocker(
  form: CreateForm,
  opts: { managedCloud: boolean; catalog: SandboxMachineProfile[] },
): string {
  if (form.image === CUSTOM_IMAGE && !form.customImage.trim())
    return 'Name an image to start from.'
  if (opts.managedCloud && sizeId(form, opts.catalog) === CUSTOM_SIZE)
    return 'Choose one of the supported fixed sandbox sizes'
  return ''
}

/** What an hour of this sandbox costs while it runs; 0 where pricing is off. */
export function hourlyEstimate(
  form: Pick<CreateForm, 'cpu' | 'memoryMb' | 'diskMb'>,
  tier: string,
): number {
  if (!pricing.enabled) return 0
  return raw * (pricing.tierMultipliers[tier] ?? 1)
}

/** "$0.07", or to four places under a cent. '' for nothing, so a zero is never shown as a price. */
export function priceWords(amount: number, currency: string): string {
  if (!Number.isFinite(amount) || amount <= 0) return ''
  const figure = amount.toFixed(amount >= 0.01 ? 2 : 4)
  return currency === 'USD' ? `$${figure}` : `${currency} ${figure}`
}

/**
 * When the sandbox this request starts stops for being idle, as a sentence,
 * or '' where one sentence would not be true everywhere.
 *
 * The retention is the figure: the gateway stops an idle sandbox once it has
 * gone unused that long, whichever of its two lifecycles runs it (the
 * reconciler turns the retention into the auto-stop interval; the older
 * reaper stops at last use plus retention). Asking for no expiration is not
 * the same on both, never stopped on one and put to sleep after the gateway's
 * own idle time on the other, so nothing is said for it.
 */
export function idleStopWords(
  request: Pick<CreateSandboxParams, 'idleRetentionSeconds'>,
  context: Pick<CreateContext, 'ttlOptions'>,
): string {
  const seconds = request.idleRetentionSeconds
  if (seconds === undefined || seconds <= 0) return ''
  const label =
    context.ttlOptions.find((option) => option.seconds === seconds)?.label ??
    `${Math.ceil(seconds / 60)} minutes`
  return `Stops after ${label} idle.`
}

// ─── The request ────────────────────────────────────────────────────

const unique = (values: string[]) => [...new Set(values)]

/**
 * The mode to send. Ranges are let through by a filter inside the sandbox,
 * which needs a network interface to filter: on deny the backends give it
 * none (Firecracker attaches no NIC, Docker uses the `none` network), so no
 * range could ever be reached. No internet with ranges is therefore sent as
 * allow with all egress blocked; with no ranges it stays deny.
 */
function sentNetworkMode(
  form: Pick<CreateForm, 'networkMode' | 'networkBlockAll'>,
  cidrs: string[],
): string {
  return form.networkMode === 'deny' && form.networkBlockAll && cidrs.length > 0
    ? 'allow'
    : form.networkMode
}

/**
 * What Start sends. No tenant: the create hook adds the organization. No
 * machine class: this page leaves that to the gateway. No auto-stop interval
 * either: the retention is what stops an idle sandbox (see idleStopWords).
 */
export function buildCreateRequest(
  form: CreateForm,
  context: CreateContext,
): CreateSandboxParams {
  const custom = form.image === CUSTOM_IMAGE
  const template = formTemplate(form, context.templates)
  const cidrs = unique(
    form.allowCidrs.map((cidr) => cidr.trim()).filter(Boolean),
  ).slice(0, MAX_ALLOW_CIDRS)
  const labels = Object.fromEntries(
    form.labels
      .filter((label) => label.key.trim())
      .map((label) => [label.key.trim(), label.value]),
  )
  const mounts = validMounts(form.mounts)
  const installation = Number(form.gitInstallationId)
  return {
    templateId:
      !custom && context.templatesFromApi
        ? (template?.id ?? form.image)
        : undefined,
    image: (custom ? form.customImage.trim() : template?.image) || undefined,
    cpuLimit: clamp(form.cpu, CPU_RANGE.min, CPU_RANGE.max),
    memoryMb: clamp(form.memoryMb, MEMORY_RANGE.min, MEMORY_RANGE.max),
    diskMb: clamp(form.diskMb, DISK_RANGE.min, DISK_RANGE.max),
    timeoutSeconds: clamp(
      form.timeoutSeconds,
      TIMEOUT_RANGE.min,
      TIMEOUT_RANGE.max,
    ),
    networkMode: sentNetworkMode(form, cidrs),
    idleRetentionSeconds: context.ttlOptions.find(
      (option) => option.value === form.ttl,
    )?.seconds,
    name: form.name.trim() || undefined,
    sshEnabled: form.sshEnabled || undefined,
    labels: Object.keys(labels).length > 0 ? labels : undefined,
    networkBlockAll: form.networkBlockAll || undefined,
    networkAllowCidrs:
      form.networkBlockAll && cidrs.length > 0 ? cidrs : undefined,
    computerUse: form.computerUse || undefined,
    tailscaleAuthKey: form.tailscaleAuthKey.trim() || undefined,
    mounts:
      mounts.length > 0
        ? mounts.map((mount) => ({
            type: mount.type,
            bucket: mount.bucket.trim(),
            mountPath: mount.mountPath.trim(),
            endpoint:
              (mountTakesEndpoint(mount.type) && mount.endpoint?.trim()) ||
              undefined,
            subpath: mount.subpath?.trim() || undefined,
            readOnly: mount.readOnly || undefined,
          }))
        : undefined,
    gitRepoUrl: form.gitRepoUrl.trim() || undefined,
    gitBranch: form.gitBranch.trim() || undefined,
    gitInstallationId: installation > 0 ? installation : undefined,
    codingAgent: form.codingAgent.trim() || undefined,
  }
}

// ─── The request, written out ───────────────────────────────────────

/** The row of the page a piece of a line belongs to; plain text has none. */
export type CreateField =
  | 'name'
  | 'image'
  | 'agent'
  | 'size'
  | 'network'
  | 'code'
  | 'storage'
  | 'ssh'
  | 'desktop'
  | 'tailnet'
  | 'commands'
  | 'labels'
  | 'kept'

export interface CreatePart {
  text: string
  /** Set when pressing this piece opens that row. */
  field?: CreateField
}

/** The environment variable every line reads the tailnet key from. */
export const TAILSCALE_KEY_ENV = 'TAILSCALE_AUTH_KEY'

/** A word as a shell takes it: bare when it is safe to, in single quotes otherwise. */
export function shellWord(value: string): string {
  return /^[A-Za-z0-9_./:@%+=,-]+$/.test(value)
    ? value
    : `'${value.replace(/'/g, `'\\''`)}'`
}

/**
 * What the gateway does with a value the line leaves out. Only what the
 * template itself fixes is here. The retention is not: left out, the gateway
 * falls back to its own figure, which is not the one this page asked for.
 */
function defaults(request: CreateSandboxParams, context: CreateContext) {
  const template = request.templateId
    ? context.templates.find(
        (item) =>
          item.id === request.templateId || item.slug === request.templateId,
      )
    : undefined
  return {
    template,
    diskMb: template?.diskMb,
    timeoutSeconds: template?.timeoutSeconds || DEFAULT_TIMEOUT_SECONDS,
  }
}

/**
 * The evs command, with only the flags `evs sandbox create` has. A flag whose
 * value is what the template or the plan gives anyway is left out; the size
 * and the network rule are always said.
 */
export function createCliParts(
  request: CreateSandboxParams,
  context: CreateContext,
): CreatePart[] {
  const given = defaults(request, context)
  const parts: CreatePart[] = [{ text: 'evs sandbox create' }]
  const flag = (
    name: string,
    value: string | number | undefined,
    field: CreateField,
  ) => {
    parts.push({ text: ` ${name}` })
    if (value !== undefined)
      parts.push(
        { text: ' ' },
        {
          text: typeof value === 'number' ? String(value) : shellWord(value),
          field,
        },
      )
  }
  if (request.name) flag('--name', request.name, 'name')
  if (given.template)
    flag('--template', given.template.slug || given.template.id, 'image')
  else if (request.image) flag('--image', request.image, 'image')
  if (request.codingAgent) flag('--coding-agent', request.codingAgent, 'agent')
  parts.push(
    { text: ' ' },
    {
      text: [
        `--cpu ${request.cpuLimit}`,
        `--memory-mb ${request.memoryMb}`,
        ...(request.diskMb !== given.diskMb
          ? [`--disk-mb ${request.diskMb}`]
          : []),
      ].join(' '),
      field: 'size',
    },
  )
  if (request.timeoutSeconds !== given.timeoutSeconds)
    flag('--timeout-seconds', request.timeoutSeconds, 'commands')
  // The CLI cannot block all egress, and the mode sent beside that rule is
  // one with a network. Deny is the nearest the CLI gets without opening up
  // what the page closed; the note under the line says the ranges are missing.
  flag(
    '--network-mode',
    request.networkBlockAll ? 'deny' : request.networkMode,
    'network',
  )
  if (request.idleRetentionSeconds !== undefined)
    flag('--idle-retention-seconds', request.idleRetentionSeconds, 'kept')
  if (request.gitRepoUrl) flag('--git-repo-url', request.gitRepoUrl, 'code')
  if (request.gitBranch) flag('--git-branch', request.gitBranch, 'code')
  if (request.gitInstallationId)
    flag('--git-installation-id', request.gitInstallationId, 'code')
  if (request.sshEnabled) flag('--ssh-enabled', undefined, 'ssh')
  return parts
}

/** A list of words as a sentence: "a", "a or b", "a, b or c". */
function listWords(words: string[], joiner: string): string {
  if (words.length <= 1) return words.join('')
  return `${words.slice(0, -1).join(', ')} ${joiner} ${words[words.length - 1]}`
}

/**
 * What the request holds that the CLI has no flag for. The SDK calls carry
 * all of it: everything this page sends is a field of the create call.
 */
export function lineGaps(request: CreateSandboxParams): string[] {
  return [
    ...(request.networkBlockAll ? ['private ranges'] : []),
    ...(request.mounts?.length ? ['storage'] : []),
    ...(request.computerUse ? ['the desktop'] : []),
    ...(request.tailscaleAuthKey ? ['the tailnet key'] : []),
    ...(request.labels ? ['labels'] : []),
  ]
}

/** The sentence under the line about what it leaves out, or '' when it says everything. */
export function lineNote(
  request: CreateSandboxParams,
  lang: 'cli' | 'node' | 'python' | 'go',
): string {
  if (lang !== 'cli') return ''
  const gaps = lineGaps(request)
  if (gaps.length === 0) return ''
  return `The CLI can't set ${listWords(gaps, 'or')} yet. The Node, Python and Go calls include ${gaps.length === 1 ? 'it' : 'them'}.`
}

type Lang = 'node' | 'python' | 'go'

/** How one language writes names and values. */
interface Dialect {
  /** A field name from its API (snake_case) name. */
  key: (snake: string) => string
  /** What stands between a name and its value. */
  is: string
  /** A 64-bit whole number. */
  long: (value: number) => string
  bool: (value: boolean) => string
  list: (items: string[]) => string
  /** A map of text to text. */
  map: (entries: [string, string][]) => string
  /** A list of records; each record is its [field, value] pairs. */
  records: (records: [string, string][][]) => string
  /** Reads an environment variable. */
  env: (name: string) => string
  indent: string
}

const camel = (snake: string) =>
  snake.replace(/_([a-z])/g, (_, letter: string) => letter.toUpperCase())
const quoted = (value: string) => JSON.stringify(value)

const DIALECTS: Record<Lang, Dialect> = {
  // The typed client: generated field names, and bigint for 64-bit numbers.
  node: {
    key: camel,
    is: ': ',
    long: (value) => `${value}n`,
    bool: String,
    list: (items) => `[${items.join(', ')}]`,
    map: (entries) =>
      `{ ${entries.map(([key, value]) => `${quoted(key)}: ${value}`).join(', ')} }`,
    records: (records) =>
      `[${records.map((record) => `{ ${record.map(([key, value]) => `${camel(key)}: ${value}`).join(', ')} }`).join(', ')}]`,
    env: (name) => `process.env.${name}`,
    indent: '  ',
  },
  python: {
    key: (snake) => snake,
    is: '=',
    long: String,
    bool: (value) => (value ? 'True' : 'False'),
    list: (items) => `[${items.join(', ')}]`,
    map: (entries) =>
      `{${entries.map(([key, value]) => `${quoted(key)}: ${value}`).join(', ')}}`,
    records: (records) =>
      `[${records.map((record) => `{${record.map(([key, value]) => `${quoted(key)}: ${value}`).join(', ')}}`).join(', ')}]`,
    env: (name) => `os.environ[${quoted(name)}]`,
    indent: '    ',
  },
  go: {
    key: quoted,
    is: ': ',
    long: String,
    bool: String,
    list: (items) => `[]string{${items.join(', ')}}`,
    map: (entries) =>
      `map[string]string{${entries.map(([key, value]) => `${quoted(key)}: ${value}`).join(', ')}}`,
    records: (records) =>
      `[]map[string]any{${records.map((record) => `{${record.map(([key, value]) => `${quoted(key)}: ${value}`).join(', ')}}`).join(', ')}}`,
    env: (name) => `os.Getenv(${quoted(name)})`,
    indent: '\t',
  },
}

/**
 * The request as lines of `field: value`, one line per row of the page, in
 * the page's order. Every field of the create call that the request sets is
 * here, under its real name. The tailnet key is read from the environment,
 * never written out. Each value is a piece of its own; the size is one
 * piece, as on the page.
 */
function requestLines(
  request: CreateSandboxParams,
  d: Dialect,
): CreatePart[][] {
  const lines: CreatePart[][] = []
  const line = (
    field: CreateField,
    pairs: ([string, string] | undefined)[],
    whole = false,
  ) => {
    const said = pairs.filter(
      (pair): pair is [string, string] => pair !== undefined,
    )
    if (said.length === 0) return
    if (whole) {
      lines.push([
        {
          text: said
            .map(([key, value]) => `${d.key(key)}${d.is}${value}`)
            .join(', '),
          field,
        },
      ])
      return
    }
    lines.push(
      said.flatMap(([key, value], index): CreatePart[] => [
        { text: `${index > 0 ? ', ' : ''}${d.key(key)}${d.is}` },
        { text: value, field },
      ]),
    )
  }
  const has = <T>(
    value: T | undefined | '' | false | 0,
    write: (value: T) => string,
    key: string,
  ): [string, string] | undefined =>
    value ? [key, write(value as T)] : undefined

  line('name', [has(request.name, quoted, 'name')])
  line('image', [
    request.templateId
      ? ['template_id', quoted(request.templateId)]
      : has(request.image, quoted, 'image'),
  ])
  line('agent', [has(request.codingAgent, quoted, 'coding_agent')])
  line(
    'size',
    [
      has(request.cpuLimit, String, 'cpu_limit'),
      has(request.memoryMb, d.long, 'memory_mb'),
      has(request.diskMb, d.long, 'disk_mb'),
    ],
    true,
  )
  line('commands', [has(request.timeoutSeconds, String, 'timeout_seconds')])
  line('network', [
    has(request.networkMode, quoted, 'network_mode'),
    has(request.networkBlockAll, d.bool, 'network_block_all'),
    has(
      request.networkAllowCidrs,
      (cidrs: string[]) => d.list(cidrs.map(quoted)),
      'network_allow_cidrs',
    ),
  ])
  line('kept', [
    has(request.idleRetentionSeconds, String, 'idle_retention_seconds'),
  ])
  line('code', [
    has(request.gitRepoUrl, quoted, 'git_repo_url'),
    has(request.gitBranch, quoted, 'git_branch'),
    has(request.gitInstallationId, d.long, 'git_installation_id'),
  ])
  line('ssh', [has(request.sshEnabled, d.bool, 'ssh_enabled')])
  line('desktop', [has(request.computerUse, d.bool, 'computer_use')])
  line('tailnet', [
    request.tailscaleAuthKey
      ? ['tailscale_auth_key', d.env(TAILSCALE_KEY_ENV)]
      : undefined,
  ])
  line('storage', [
    has(
      request.mounts,
      (mounts: SandboxStorageMount[]) =>
        d.records(
          mounts.map((mount) => [
            ['type', quoted(mount.type)],
            ['bucket', quoted(mount.bucket)],
            ['mount_path', quoted(mount.mountPath)],
            ...(mount.subpath
              ? [['subpath', quoted(mount.subpath)] as [string, string]]
              : []),
            ...(mount.endpoint
              ? [['endpoint', quoted(mount.endpoint)] as [string, string]]
              : []),
            ...(mount.readOnly
              ? [['read_only', d.bool(true)] as [string, string]]
              : []),
          ]),
        ),
      'mounts',
    ),
  ])
  line('labels', [
    has(
      request.labels,
      (labels: Record<string, string>) =>
        d.map(
          Object.entries(labels).map(([key, value]) => [key, quoted(value)]),
        ),
      'labels',
    ),
  ])
  return lines
}

function sdkParts(
  open: string,
  close: string,
  request: CreateSandboxParams,
  lang: Lang,
): CreatePart[] {
  const d = DIALECTS[lang]
  return [
    { text: open },
    ...requestLines(request, d).flatMap((line) => [
      { text: `\n${d.indent}` },
      ...line,
      { text: ',' },
    ]),
    { text: `\n${close}` },
  ]
}

/**
 * The Node call, on the typed client: `client.agents.sandboxes.create` takes
 * the generated request, so the names are camelCase and it needs no session.
 */
export function createNodeParts(request: CreateSandboxParams): CreatePart[] {
  return sdkParts(
    `${NODE_IMPORT}const sandbox = await client.agents.sandboxes.create({`,
    '});',
    request,
    'node',
  )
}

export function createPythonParts(request: CreateSandboxParams): CreatePart[] {
  return sdkParts(
    `${request.tailscaleAuthKey ? 'import os\n' : ''}${PYTHON_OPEN}`,
    ')',
    request,
    'python',
  )
}

export function createGoParts(request: CreateSandboxParams): CreatePart[] {
  return sdkParts(GO_OPEN, '})', request, 'go')
}

/** The line in `lang`. */
export function createParts(
  request: CreateSandboxParams,
  context: CreateContext,
  lang: 'cli' | Lang,
): CreatePart[] {
  switch (lang) {
    case 'cli':
      return createCliParts(request, context)
    case 'node':
      return createNodeParts(request)
    case 'python':
      return createPythonParts(request)
    default:
      return createGoParts(request)
  }
}
