// The coding-agent kit: what a user hands to Claude Code, Codex or any MCP
// client so it can set Everstack up in their repo. Pure text builders.
//
// The MCP tools named in the prompt ship with the platform MCP server. The
// console only names them; nothing here calls them or needs them to exist.

export type KitPart = 'route' | 'trace' | 'sand' | 'agent'

export const KIT_ORDER: readonly KitPart[] = ['route', 'trace', 'sand', 'agent']

export interface KitPartInfo {
  label: string
  // What the map does when this part is live.
  lights: string
  // The progress line once it is.
  live: string
  // The milestones that make this part live.
  ids: readonly string[]
}

export const KIT_PARTS: Record<KitPart, KitPartInfo> = {
  route: {
    label: 'Route model calls',
    lights: 'Lights your app on the map when its first call comes through.',
    live: 'Your app calls through your gateway',
    ids: ['r2'],
  },
  trace: {
    label: 'Tracing',
    lights: 'Lights the trace wire when the first spans arrive.',
    live: 'Traces arriving',
    ids: ['t1'],
  },
  sand: {
    label: 'A sandbox',
    lights: 'Starts a sandbox and runs one command in it.',
    live: 'Sandbox ran a command',
    ids: ['s1', 's2'],
  },
  agent: {
    label: 'An agent',
    lights: 'Creates an agent, runs it once and gives it a webhook.',
    live: 'Agent ran once',
    ids: ['a1', 'a2'],
  },
}

export function kitPartLive(part: KitPart, lit: ReadonlySet<string>): boolean {
  return KIT_PARTS[part].ids.every((id) => lit.has(id))
}

// ── Connecting ───────────────────────────────────────────────────────────

export const KEY_ENV = 'EVERSTACK_API_KEY'
export const BASE_ENV = 'EVERSTACK_BASE_URL'
export const KEY_PLACEHOLDER = 'your-agent-setup-key'
export const MCP_SERVER_NAME = 'everstack'

function trimBase(base: string): string {
  return base.replace(/\/+$/, '')
}

export function mcpUrl(base: string): string {
  return `${trimBase(base)}/mcp`
}

// The two variables the agent's terminal needs. `key` is the secret when it
// is held in memory, otherwise the placeholder.
export function kitEnv(base: string, key: string | null): string {
  return [
    `export ${KEY_ENV}=${key ?? KEY_PLACEHOLDER}`,
    `export ${BASE_ENV}=${trimBase(base)}`,
  ].join('\n')
}

export type McpClientId = 'claude' | 'codex' | 'other'

export const MCP_CLIENTS: readonly { id: McpClientId; label: string }[] = [
  { id: 'claude', label: 'Claude Code' },
  { id: 'codex', label: 'Codex' },
  { id: 'other', label: 'Other' },
]

// The one-time command that registers the MCP server. Both read the key
// from the environment, so the secret never lands in shell history. Other
// clients get the URL and header to paste instead.
export function mcpCommand(client: McpClientId, base: string): string | null {
  const url = mcpUrl(base)
  if (client === 'claude') {
    return [
      `claude mcp add --transport http ${MCP_SERVER_NAME} \\`,
      `  ${url} \\`,
      `  --header "Authorization: Bearer $${KEY_ENV}"`,
    ].join('\n')
  }
  if (client === 'codex') {
    return [
      `codex mcp add ${MCP_SERVER_NAME} \\`,
      `  --url ${url} \\`,
      `  --bearer-token-env-var ${KEY_ENV}`,
    ].join('\n')
  }
  return null
}

export function mcpHeader(key: string | null): string {
  return `Authorization: Bearer ${key ?? KEY_PLACEHOLDER}`
}

// A multi-line shell command as the single line to paste.
export function oneLine(command: string): string {
  return command.replace(/ \\\n\s*/g, ' ')
}

// ── SDK and docs ─────────────────────────────────────────────────────────

export const DOCS_FOR_AGENTS = 'https://docs.everstack.ai/llms.txt'

export type SdkLang = 'python' | 'node'

export const SDKS: Record<SdkLang, { label: string; install: string; init: string }> = {
  python: {
    label: 'Python',
    install: 'pip install everstack',
    init: [
      'from everstack import Everstack',
      '',
      `# reads ${KEY_ENV} and ${BASE_ENV}`,
      'client = Everstack()',
    ].join('\n'),
  },
  node: {
    label: 'Node',
    install: 'npm install @everstack/node',
    init: [
      'import Everstack from "@everstack/node";',
      '',
      `// reads ${KEY_ENV} and ${BASE_ENV}`,
      'const client = new Everstack();',
    ].join('\n'),
  },
}

// ── The setup prompt ─────────────────────────────────────────────────────

function partTask(part: KitPart, base: string): string {
  switch (part) {
    case 'route':
      return `Route model calls. Call everstack_models to pick a model this gateway can route to. Point the app's existing OpenAI client at ${base}/v1 with the key from ${KEY_ENV}, or use the Everstack SDK for new code (pip install everstack, or npm install @everstack/node). Then run the app once so it makes one model call.`
    case 'trace':
      return `Tracing. Add OpenTelemetry, with zero-code auto-instrumentation if the language allows. Export to ${base} over http/protobuf, with the header "Authorization: Bearer" followed by the key from ${KEY_ENV}. Run the app once, then call traces_recent to confirm the spans arrived.`
    case 'sand':
      return 'Sandbox. Call sandbox_create to start one sandbox, run uname -sr in it with sandbox_exec, check it with sandbox_list, then stop it with sandbox_stop.'
    case 'agent':
      return 'Agent. Call agent_create to make an agent named support-triage with a short support system prompt, then run one turn with run_agent using a sample customer message. Then call trigger_create_webhook for it and send the signed curl example it returns.'
  }
}

// One prompt, built from the parts picked: read the setup, do the parts,
// check the result. `parts` is taken in kit order whatever order it arrives.
export function kitPrompt(base: string, parts: readonly KitPart[]): string {
  const origin = trimBase(base)
  const tasks = KIT_ORDER.filter((p) => parts.includes(p)).map(
    (p, i) => `${i + 1}. ${partTask(p, origin)}`,
  )
  return [
    `Set up Everstack in this repo. My gateway is ${origin}. The API key is in ${KEY_ENV} and the gateway URL is in ${BASE_ENV}. Never print, log or commit the key.`,
    `Start by calling everstack_setup on the ${MCP_SERVER_NAME} MCP server. It returns the base URL, the variable names, a model id and the snippets for this repo's language. The docs are at ${DOCS_FOR_AGENTS}.`,
    ...(tasks.length > 0 ? ['Then do these parts, in order:', ...tasks] : []),
    'When you are done, call everstack_check. It reports which parts are live and what is left. Fix anything it lists, then tell me what you changed.',
  ].join('\n\n')
}
