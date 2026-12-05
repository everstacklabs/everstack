/**
 * A sandbox that does not exist yet: the few values that decide what it will
 * be, and the ways of asking for it in writing (the evs CLI line and the
 * Node, Python and Go SDK calls). The empty state shows the line as its form; the draft page
 * turns the same values into the create request.
 *
 * Pure functions only, so the line on screen, the line that is copied and the
 * request that is sent can be tested against each other.
 */
import type { CreateSandboxParams, SandboxTemplate } from '@/server/sandbox'
import type { SandboxSizeOption } from './sandbox-model'

export type DraftNetwork = 'allow' | 'deny'

export interface SandboxDraft {
  /** A template slug: "ubuntu". */
  template: string
  cpu: number
  memoryMb: number
  network: DraftNetwork
}

/** What the address bar carries for a draft. Everything is optional there. */
export interface DraftSearch {
  template?: string
  cpu?: number
  memory?: number
  network?: string
}

/** The idle time a new sandbox stops after, in minutes. */
export const DRAFT_AUTO_STOP_MINUTES = 15
/**
 * The same time as a retention, in seconds. The gateway has two lifecycles
 * and each reads one of the two: the reconciler takes the auto-stop interval,
 * the older reaper ignores it and stops an idle sandbox at its retention.
 * Sending both is what makes "stops after 15 min idle" true on either.
 */
export const DRAFT_IDLE_RETENTION_SECONDS = DRAFT_AUTO_STOP_MINUTES * 60

export const DEFAULT_TEMPLATE = 'ubuntu'

/** What can be picked where the gateway takes any CPU and memory. */
export const CPU_CHOICES = [0.5, 1, 2, 4, 8]
export const MEMORY_CHOICES = [512, 1024, 2048, 4096, 8192, 16384]

export interface DraftLimits {
  /** Fixed sizes this gateway offers. Empty when it takes any values. */
  sizes: SandboxSizeOption[]
  /** The most CPU and memory one sandbox may have, when the gateway says. */
  maxCpu?: number
  maxMemoryMb?: number
}

const SMALL = { cpu: 1, memoryMb: 1024 }

/** The largest offered size up to small: a sensible first sandbox on any plan. */
export function defaultSize(sizes: SandboxSizeOption[]): SandboxSizeOption | undefined {
  const upToSmall = sizes.filter((size) => size.cpu <= SMALL.cpu && size.memoryMb <= SMALL.memoryMb)
  const pool = upToSmall.length > 0 ? upToSmall : sizes
  return [...pool].sort((a, b) => b.cpu - a.cpu || b.memoryMb - a.memoryMb)[upToSmall.length > 0 ? 0 : pool.length - 1]
}

export function cpuChoices(limits: DraftLimits): number[] {
  const max = limits.maxCpu && limits.maxCpu > 0 ? limits.maxCpu : Infinity
  const allowed = CPU_CHOICES.filter((cpu) => cpu <= max)
  return allowed.length > 0 ? allowed : [CPU_CHOICES[0]]
}

export function memoryChoices(limits: DraftLimits): number[] {
  const max = limits.maxMemoryMb && limits.maxMemoryMb > 0 ? limits.maxMemoryMb : Infinity
  const allowed = MEMORY_CHOICES.filter((mb) => mb <= max)
  return allowed.length > 0 ? allowed : [MEMORY_CHOICES[0]]
}

const largestUpTo = (choices: number[], cap: number) => [...choices].reverse().find((value) => value <= cap) ?? choices[0]

/**
 * A complete draft from whatever the address bar holds. Anything missing,
 * unknown or over the limit falls back to a value that can be created, so a
 * stale or hand-edited link still opens on something real.
 */
export function draftFrom(search: DraftSearch, templates: Pick<SandboxTemplate, 'slug'>[], limits: DraftLimits): SandboxDraft {
  const known = templates.map((template) => template.slug)
  const template =
    search.template && (known.length === 0 || known.includes(search.template))
      ? search.template
      : known.includes(DEFAULT_TEMPLATE) || known.length === 0
        ? DEFAULT_TEMPLATE
        : known[0]

  let cpu: number
  let memoryMb: number
  if (limits.sizes.length > 0) {
    const size =
      limits.sizes.find((item) => item.cpu === search.cpu && item.memoryMb === search.memory) ?? defaultSize(limits.sizes)!
    cpu = size.cpu
    memoryMb = size.memoryMb
  } else {
    const cpus = cpuChoices(limits)
    const memories = memoryChoices(limits)
    cpu = search.cpu !== undefined && cpus.includes(search.cpu) ? search.cpu : largestUpTo(cpus, SMALL.cpu)
    memoryMb =
      search.memory !== undefined && memories.includes(search.memory) ? search.memory : largestUpTo(memories, SMALL.memoryMb)
  }

  return { template, cpu, memoryMb, network: search.network === 'deny' ? 'deny' : 'allow' }
}

/** The address-bar form of a draft. */
export function draftSearch(draft: SandboxDraft): Required<DraftSearch> {
  return { template: draft.template, cpu: draft.cpu, memory: draft.memoryMb, network: draft.network }
}

// ─── The line, in pieces ────────────────────────────────────────────

/** Which value a piece of the line stands for; plain text has none. */
export type DraftField = 'template' | 'size' | 'cpu' | 'memory' | 'network'

export interface LinePart {
  text: string
  /** Set when pressing this piece changes a value. */
  field?: DraftField
}

/**
 * The size as one piece where the gateway has fixed sizes (CPU and memory
 * change together), and as two where it takes any values.
 */
const sizeParts = (cpu: LinePart, memory: LinePart, joiner: string, fixedSizes: boolean): LinePart[] =>
  fixedSizes ? [{ text: `${cpu.text}${joiner}${memory.text}`, field: 'size' }] : [cpu, { text: joiner }, memory]

/** How each SDK call opens, shared with the full create page (create-request.ts). */
export const NODE_IMPORT = 'import Everstack from "@everstack/node";\n\nconst client = new Everstack();\n'
export const PYTHON_OPEN = 'from everstack import Everstack\n\nclient = Everstack()\nsandbox = client.agents.sandboxes.create('
export const GO_OPEN =
  'import everstack "github.com/everstacklabs/everstack/packages/sdks/everstack-go"\n\n' +
  'client := everstack.NewClient(os.Getenv("EVERSTACK_API_KEY"))\n' +
  'sandbox, err := client.Agents.Sandboxes.Create(context.Background(), map[string]any{'

export function cliParts(draft: SandboxDraft, opts: { fixedSizes: boolean; machineClass?: string }): LinePart[] {
  return [
    { text: 'evs sandbox create --template ' },
    { text: draft.template, field: 'template' },
    { text: ' ' },
    ...sizeParts(
      { text: `--cpu ${draft.cpu}`, field: 'cpu' },
      { text: `--memory-mb ${draft.memoryMb}`, field: 'memory' },
      ' ',
      opts.fixedSizes,
    ),
    ...(opts.machineClass ? [{ text: ` --machine-class ${opts.machineClass}` }] : []),
    { text: ' --network-mode ' },
    { text: draft.network, field: 'network' },
  ]
}

export function nodeParts(draft: SandboxDraft, opts: { fixedSizes: boolean; templateId: string }): LinePart[] {
  return [
    { text: `${NODE_IMPORT}const sandbox = await client.agents.createSandbox({\n  session_id: "",\n  template_id: ` },
    { text: JSON.stringify(opts.templateId), field: 'template' },
    { text: ',\n  ' },
    ...sizeParts(
      { text: `cpu_limit: ${draft.cpu}`, field: 'cpu' },
      { text: `memory_mb: ${draft.memoryMb}`, field: 'memory' },
      ', ',
      opts.fixedSizes,
    ),
    { text: ',\n  network_mode: ' },
    { text: JSON.stringify(draft.network), field: 'network' },
    { text: ',\n});' },
  ]
}

export function pythonParts(draft: SandboxDraft, opts: { fixedSizes: boolean; templateId: string }): LinePart[] {
  return [
    { text: `${PYTHON_OPEN}\n    template_id=` },
    { text: JSON.stringify(opts.templateId), field: 'template' },
    { text: ',\n    ' },
    ...sizeParts(
      { text: `cpu_limit=${draft.cpu}`, field: 'cpu' },
      { text: `memory_mb=${draft.memoryMb}`, field: 'memory' },
      ', ',
      opts.fixedSizes,
    ),
    { text: ',\n    network_mode=' },
    { text: JSON.stringify(draft.network), field: 'network' },
    { text: ',\n)' },
  ]
}

export function goParts(draft: SandboxDraft, opts: { fixedSizes: boolean; templateId: string }): LinePart[] {
  return [
    { text: `${GO_OPEN}\n\t"template_id": ` },
    { text: JSON.stringify(opts.templateId), field: 'template' },
    { text: ',\n\t' },
    ...sizeParts(
      { text: `"cpu_limit": ${draft.cpu}`, field: 'cpu' },
      { text: `"memory_mb": ${draft.memoryMb}`, field: 'memory' },
      ', ',
      opts.fixedSizes,
    ),
    { text: ',\n\t"network_mode": ' },
    { text: JSON.stringify(draft.network), field: 'network' },
    { text: ',\n})' },
  ]
}

/** The line as it is copied. */
export const lineText = (parts: { text: string }[]) => parts.map((part) => part.text).join('')

// ─── The request ────────────────────────────────────────────────────

/** The template a draft names, by slug or id; undefined while templates load. */
export function draftTemplate<T extends Pick<SandboxTemplate, 'id' | 'slug'>>(draft: SandboxDraft, templates: T[]): T | undefined {
  return templates.find((template) => template.slug === draft.template || template.id === draft.template)
}

const NAME_FIRST = ['bold', 'calm', 'cozy', 'fair', 'fond', 'glad', 'keen', 'kind', 'lush', 'mild', 'neat', 'pale', 'rosy', 'soft', 'tidy', 'warm', 'wide', 'wise']
const NAME_SECOND = ['bee', 'elk', 'fawn', 'fox', 'hare', 'hawk', 'jay', 'koi', 'lark', 'lynx', 'moth', 'newt', 'owl', 'seal', 'swan', 'tern', 'wolf', 'wren']

/**
 * A short name for a new sandbox, like "calm-fox", that no sandbox in `taken`
 * has. Not every gateway names a sandbox by itself, so the draft brings one.
 */
export function draftName(taken: Iterable<string>, random: () => number = Math.random): string {
  const used = new Set([...taken].map((name) => name.trim().toLowerCase()))
  const pick = (words: string[]) => words[Math.min(words.length - 1, Math.floor(random() * words.length))]
  let name = ''
  for (let attempt = 0; attempt < 24; attempt++) {
    name = `${pick(NAME_FIRST)}-${pick(NAME_SECOND)}`
    if (!used.has(name)) return name
  }
  for (let n = 2; ; n++) {
    if (!used.has(`${name}-${n}`)) return `${name}-${n}`
  }
}

/**
 * What Start sends. No tenant: the gateway takes that from who is signed in.
 * `requestId` is only passed by a caller that knows this gateway accepts it.
 */
export function createParams(
  draft: SandboxDraft,
  opts: { templateId: string; name?: string; diskMb?: number; machineClass?: string; requestId?: string },
): CreateSandboxParams {
  return {
    ...(opts.name ? { name: opts.name } : {}),
    templateId: opts.templateId,
    cpuLimit: draft.cpu,
    memoryMb: draft.memoryMb,
    ...(opts.diskMb ? { diskMb: opts.diskMb } : {}),
    networkMode: draft.network,
    autoStopInterval: DRAFT_AUTO_STOP_MINUTES,
    idleRetentionSeconds: DRAFT_IDLE_RETENTION_SECONDS,
    ...(opts.machineClass ? { machineClass: opts.machineClass } : {}),
    ...(opts.requestId ? { requestId: opts.requestId } : {}),
  }
}

/**
 * What a retry key is filed under: the same draft retried reuses its key, a
 * different draft gets its own. The gateway refuses a key reused with
 * different values, so every value that is sent is part of this.
 */
export function draftKey(draft: SandboxDraft, opts: { templateId: string; diskMb?: number; machineClass?: string }): string {
  return [opts.templateId, draft.cpu, draft.memoryMb, opts.diskMb ?? 0, draft.network, opts.machineClass ?? '', DRAFT_AUTO_STOP_MINUTES, DRAFT_IDLE_RETENTION_SECONDS].join('|')
}
