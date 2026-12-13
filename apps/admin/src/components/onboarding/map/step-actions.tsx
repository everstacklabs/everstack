// The real work behind each step. Every action here goes through a hook or
// server call the console already has; none of them marks a step done. A
// step completes when the server's milestone arrives, and only then.
import { isSandboxRunning, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import { useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useQueryClient } from '@tanstack/react-query'
import {
  Bot,
  CornerDownLeft,
  ExternalLink,
  KeyRound,
  ListTree,
  Mail,
  Play,
  SquareTerminal,
  Webhook,
} from 'lucide-react'
import { Button, Input, Textarea } from '@everstack/ui/components'
import { useCreateAgent } from '@/hooks/deployments/use-agents'
import { useCreateTrigger } from '@/hooks/deployments/use-agent-triggers'
import { useSandboxInstances, useStartNewSandbox } from '@/hooks/deployments/use-sandbox'
import {
  useCreateAlertRule,
  useCreateNotificationTarget,
  useNotificationTargets,
  useUpdateNotificationTarget,
} from '@/hooks/observability/use-alerts'
import { MODEL_TRIAL_QUERY_KEY } from '@/hooks/billing/use-model-trial'
import {
  AlertCategory,
  AlertSeverity,
  ComparisonOperator,
  NotificationTargetType,
} from '@/server/alerts'
import { createSession } from '@/server/agents'
import { createExecSession, executeExecSessionCommand } from '@/server/sandbox'
import { listRichTraces } from '@/server/traces'
import { useAgentSessionStore } from '@/stores/agent-session-store'
import { DEFAULT_KEY_PROVIDER, quickstartModel } from '@/lib/first-request'
import {
  applyTrialRefusal,
  applyTrialRemaining,
  type ModelTrial,
  type TrialUpdate,
} from '@/lib/model-trial'
import {
  createParams,
  draftFrom,
  draftName,
  draftTemplate,
} from '@/components/deployments/sandbox/command-line'
import { useSandboxDraftOptions } from '@/components/deployments/sandbox/use-sandbox-draft'
import { AddKeyCard } from '../add-key-card'
import { InlineFirstRequest } from '../first-request'
import { KEY_ENV } from '@/lib/onboarding-map/kit'
import { useMapActions } from './map-actions'
import { Code, Do, DoItem, ErrorNote, KeyValue, maskKey, Seg, Tip, Waiting } from './parts'

function message(err: unknown, fallback: string): string {
  return err instanceof Error && err.message ? err.message : fallback
}

// ── The setup key ────────────────────────────────────────────────────────
// Steps that happen in the user's own code need a key. It is created on a
// press, never just because a step was opened.

function SetupKeyRow({ stepId }: { stepId: string }) {
  const a = useMapActions()
  if (a.setupKey) {
    return (
      <KeyValue
        label="Your key"
        shown={maskKey(a.setupKey.secret)}
        copy={a.setupKey.secret}
        secret
        onCopied={() => a.listen(stepId)}
      />
    )
  }
  return (
    <>
      <div className="flex flex-wrap items-center gap-2">
        <Button
          type="button"
          size="sm"
          onClick={() => void a.createSetupKey()}
          disabled={a.setupKeyPending}
          aria-busy={a.setupKeyPending || undefined}
        >
          <KeyRound />
          Create key
        </Button>
        <Tip>Named Agent setup. You can revoke it under API keys.</Tip>
      </div>
      {a.setupKeyExists && !a.setupKeyError && (
        <Tip>A key's secret is shown once, so this makes a fresh one.</Tip>
      )}
      {a.setupKeyError && <ErrorNote>{a.setupKeyError}</ErrorNote>}
    </>
  )
}

const keyOr = (key: { secret: string } | null, placeholder: string) => key?.secret ?? placeholder
const shownKey = (key: { secret: string } | null, placeholder: string) =>
  key ? maskKey(key.secret) : placeholder

// ── Route calls ──────────────────────────────────────────────────────────

function FirstRequest() {
  const a = useMapActions()
  const queryClient = useQueryClient()
  const { models } = a

  // What a send learned about the free requests: keep the cached count in
  // step, and re-read whenever the state itself may have changed.
  const onTrialUpdate = (update: TrialUpdate) => {
    if (update.kind === 'remaining') {
      const old = queryClient.getQueryData<ModelTrial | null>(MODEL_TRIAL_QUERY_KEY)
      if (!old) return
      const next = applyTrialRemaining(old, update.remaining)
      queryClient.setQueryData<ModelTrial | null>(MODEL_TRIAL_QUERY_KEY, next)
      if (next.state !== old.state) {
        void queryClient.invalidateQueries({ queryKey: MODEL_TRIAL_QUERY_KEY })
      }
      return
    }
    if (update.kind === 'refused') {
      queryClient.setQueryData<ModelTrial | null>(MODEL_TRIAL_QUERY_KEY, (old) =>
        old ? applyTrialRefusal(old, update.reason) : old,
      )
    }
    void queryClient.invalidateQueries({ queryKey: MODEL_TRIAL_QUERY_KEY })
  }

  return (
    <Do>
      <DoItem text="Type a question, or keep this one. Enter sends it.">
        {/* Any press or Enter in the box is a send: start listening. The rail
            is narrow, so the box and its button stack instead of sharing a row. */}
        <div
          className="[&_.items-end]:flex-col [&_.items-end]:items-stretch"
          onClickCapture={(e) => {
            if ((e.target as HTMLElement).closest('button')) a.listen('r1')
          }}
          onKeyDownCapture={(e) => {
            if (e.key === 'Enter' && !e.shiftKey) a.listen('r1')
          }}
        >
          <InlineFirstRequest
            activePath="gateway"
            firstAgentId={null}
            model={models.testModel?.model ?? null}
            testKey={a.testKey}
            onKey={a.setTestKey}
            trial={models.trial}
            usingTrial={models.usingTrial}
            onTrialUpdate={onTrialUpdate}
            loading={models.loading}
          />
        </div>
      </DoItem>
    </Do>
  )
}

type CodeLang = 'python' | 'node' | 'curl'
const CODE_LANGS: readonly { id: CodeLang; label: string }[] = [
  { id: 'python', label: 'Python' },
  { id: 'node', label: 'Node' },
  { id: 'curl', label: 'curl' },
]

function clientSnippet(lang: CodeLang, base: string, model: string): string {
  if (lang === 'python') {
    return [
      'client = OpenAI(',
      `    base_url="${base}/v1",`,
      `    api_key=os.environ["${KEY_ENV}"],`,
      ')',
    ].join('\n')
  }
  if (lang === 'node') {
    return [
      'const client = new OpenAI({',
      `  baseURL: "${base}/v1",`,
      `  apiKey: process.env.${KEY_ENV},`,
      '});',
    ].join('\n')
  }
  return [
    `curl ${base}/v1/chat/completions \\`,
    `  -H "Authorization: Bearer $${KEY_ENV}" \\`,
    '  -H "Content-Type: application/json" \\',
    `  -d '{"model":"${model}","messages":[{"role":"user","content":"hi"}]}'`,
  ].join('\n')
}

function FromYourCode() {
  const a = useMapActions()
  const [lang, setLang] = useState<CodeLang>('python')
  const listen = () => a.listen('r2')
  const model = quickstartModel(a.models.testModel?.model ?? null, DEFAULT_KEY_PROVIDER)
  const snippet = clientSnippet(lang, a.base, model)
  return (
    <Do>
      <DoItem text="Create a key for your app.">
        <SetupKeyRow stepId="r2" />
      </DoItem>
      <DoItem text="Where your app runs, save it as an environment variable:">
        <Code
          shown={`export ${KEY_ENV}=${shownKey(a.setupKey, 'your-key')}`}
          copy={`export ${KEY_ENV}=${keyOr(a.setupKey, 'your-key')}`}
          secret={a.setupKey !== null}
          onCopied={listen}
        />
      </DoItem>
      <DoItem
        text={
          lang === 'curl'
            ? 'Or send one call straight from a terminal:'
            : 'Open the file where you create your OpenAI client. Point it at your gateway:'
        }
      >
        <Seg value={lang} onChange={setLang} options={CODE_LANGS} label="Language" />
        <Code shown={snippet} copy={snippet} onCopied={listen} />
      </DoItem>
      <DoItem text="Run your app so it makes one model call. Keep this tab open.">
        <Waiting>Waiting for a call from your code. It can take a few seconds to show.</Waiting>
      </DoItem>
    </Do>
  )
}

function OwnKey() {
  const a = useMapActions()
  const navigate = useNavigate()
  return (
    <Do>
      <DoItem text="Create an API key on your provider's site. For OpenAI it starts with sk-.">
        <div>
          <Button asChild variant="ghost" size="sm">
            <a href="https://platform.openai.com/api-keys" target="_blank" rel="noopener noreferrer">
              <ExternalLink />
              Open OpenAI's key page
            </a>
          </Button>
        </div>
      </DoItem>
      <DoItem text="Paste it here and save. We check it with the provider, then seal it in your gateway.">
        <AddKeyCard
          title="Your model key"
          saveLabel="Save key"
          onSaved={() => a.listen('r3')}
          onOtherProvider={() => navigate({ to: '/vault/llm-providers' })}
        />
      </DoItem>
    </Do>
  )
}

// ── Trace your app ───────────────────────────────────────────────────────

type OtelLang = 'python' | 'node'
const OTEL_LANGS: readonly { id: OtelLang; label: string }[] = [
  { id: 'python', label: 'Python' },
  { id: 'node', label: 'Node' },
]
const OTEL: Record<OtelLang, { install: string; run: string }> = {
  python: {
    install: 'pip install opentelemetry-distro opentelemetry-exporter-otlp\nopentelemetry-bootstrap -a install',
    run: 'opentelemetry-instrument python app.py',
  },
  node: {
    install: 'npm install @opentelemetry/api @opentelemetry/auto-instrumentations-node',
    run: 'node --require @opentelemetry/auto-instrumentations-node/register app.js',
  },
}

function FirstTrace() {
  const a = useMapActions()
  const [lang, setLang] = useState<OtelLang>('python')
  const listen = () => a.listen('t1')
  const header = (key: string) => `Authorization=Bearer%20${key}`
  return (
    <Do>
      <DoItem text="Install OpenTelemetry for your language:">
        <Seg value={lang} onChange={setLang} options={OTEL_LANGS} label="Language" />
        <Code shown={OTEL[lang].install} copy={OTEL[lang].install} onCopied={listen} />
      </DoItem>
      <DoItem text="Set these three variables where your app runs:">
        {!a.setupKey && <SetupKeyRow stepId="t1" />}
        <KeyValue label="OTEL_EXPORTER_OTLP_ENDPOINT" shown={a.base} copy={a.base} onCopied={listen} />
        <KeyValue
          label="OTEL_EXPORTER_OTLP_HEADERS"
          shown={header(shownKey(a.setupKey, 'your-key'))}
          copy={header(keyOr(a.setupKey, 'your-key'))}
          secret={a.setupKey !== null}
          onCopied={listen}
        />
        <KeyValue
          label="OTEL_EXPORTER_OTLP_PROTOCOL"
          shown="http/protobuf"
          copy="http/protobuf"
          onCopied={listen}
        />
      </DoItem>
      <DoItem text="Start your app with tracing on, and make it do one thing:">
        <Code shown={OTEL[lang].run} copy={OTEL[lang].run} onCopied={listen} />
        <Waiting>Waiting for your first spans. They can take a few seconds to show.</Waiting>
      </DoItem>
    </Do>
  )
}

function OpenTrace() {
  const a = useMapActions()
  const navigate = useNavigate()
  const [opening, setOpening] = useState(false)
  // The newest trace if it can be found, the list if not. Opening a trace
  // is what lights this step, wherever it is opened from.
  const open = async () => {
    setOpening(true)
    a.listen('t2')
    let trace: string | undefined
    try {
      const res = await listRichTraces({ limit: 1 })
      trace = res.traces[0]?.id
    } catch {
      // The list is still the right place to land.
    }
    void navigate({ to: '/observability/traces', search: trace ? { trace } : {} })
  }
  return (
    <Do>
      <DoItem text="Open your newest trace.">
        <div>
          <Button type="button" size="sm" onClick={() => void open()} disabled={opening}>
            <ListTree />
            Open the newest trace
          </Button>
        </div>
      </DoItem>
      <DoItem text="Look for the longest bar. That is where your time goes." />
    </Do>
  )
}

const ERROR_RULE = {
  name: 'Error rate above 5%',
  description: 'Emails you when more than 5% of requests fail for 5 minutes.',
  metric: 'error_rate',
  // A ratio from 0 to 1.
  threshold: 0.05,
  durationSeconds: 300,
}

function ErrorEmail() {
  const a = useMapActions()
  const navigate = useNavigate()
  const { data: targets, isPending: targetsLoading } = useNotificationTargets({ targetType: NotificationTargetType.EMAIL })
  const createTarget = useCreateNotificationTarget()
  const updateTarget = useUpdateNotificationTarget()
  const createRule = useCreateAlertRule()
  const [busy, setBusy] = useState(false)
  const [sent, setSent] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const turnOn = async () => {
    setBusy(true)
    setError(null)
    try {
      // Reuse an email destination when there is one: some plans allow one.
      if (!targets) throw new Error('Your email destinations could not be read. Open Alerts to try again.')
      const existingTarget = targets.find((target) => target.enabled) ?? targets[0]
      let targetId: string | undefined = existingTarget?.id
      if (existingTarget && !existingTarget.enabled) {
        await updateTarget.mutateAsync({ id: existingTarget.id, enabled: true })
      }
      if (!targetId) {
        if (!a.email) throw new Error('Your account has no email address to send to.')
        const res = await createTarget.mutateAsync({
          name: 'My email',
          targetType: NotificationTargetType.EMAIL,
          emailAddresses: [a.email],
          minSeverity: AlertSeverity.WARNING,
          enabled: true,
        })
        targetId = res.target?.id
      }
      if (!targetId) throw new Error('The email destination could not be created.')
      await createRule.mutateAsync({
        ...ERROR_RULE,
        category: AlertCategory.PERFORMANCE,
        severity: AlertSeverity.WARNING,
        operator: ComparisonOperator.GT,
        enabled: true,
        targetIds: [targetId],
      })
      setSent(true)
      a.listen('t3')
    } catch (err) {
      setError(message(err, 'The alert could not be created.'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Do>
      <DoItem
        text={
          a.email
            ? `Turn on the error alert. It emails ${targets?.[0] ? 'your alert address' : a.email}.`
            : 'Turn on the error alert.'
        }
      >
        {sent ? (
          <Waiting>Alert created. Lighting it on the map.</Waiting>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button type="button" size="sm" onClick={() => void turnOn()} disabled={busy || targetsLoading} aria-busy={busy || undefined}>
              <Mail />
              Email me when errors start
            </Button>
            <Tip>Fires when over 5% of requests fail for 5 minutes.</Tip>
          </div>
        )}
        {error && (
          <>
            <ErrorNote>{error}</ErrorNote>
            <div>
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => navigate({ to: '/observability/alerts', search: { tab: 'rules' } })}
              >
                Open Alerts
              </Button>
            </div>
          </>
        )}
      </DoItem>
    </Do>
  )
}

// ── Run code ─────────────────────────────────────────────────────────────

function StartSandbox({ again = false }: { again?: boolean }) {
  const a = useMapActions()
  const options = useSandboxDraftOptions()
  const { data: existing } = useSandboxInstances()
  const start = useStartNewSandbox()
  const [error, setError] = useState<string | null>(null)
  const [started, setStarted] = useState(false)

  const draft = draftFrom({}, options.templates, options.limits)
  const template = draftTemplate(draft, options.templates)
  const size = options.limits.sizes.find(
    (s) => s.cpu === draft.cpu && s.memoryMb === draft.memoryMb,
  )

  const run = async () => {
    if (!template) return
    setError(null)
    try {
      const created = await start.mutateAsync(
        createParams(draft, {
          templateId: template.id,
          name: draftName((existing?.instances ?? []).map((i) => i.name ?? '')),
          diskMb: size?.diskMb,
          machineClass: options.machineClass || undefined,
        }),
      )
      a.noteSandbox(created.id)
      a.listen('s1')
      setStarted(true)
    } catch (err) {
      setError(message(err, 'The sandbox could not be started.'))
    }
  }

  const gib = draft.memoryMb / 1024
  return (
    <Do>
      <DoItem text={again ? 'Start a sandbox to run your command.' : 'Press Start. Small is enough to try.'}>
        {started && !error ? (
          <Waiting>Starting your sandbox. This takes a few seconds.</Waiting>
        ) : (
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="button"
              size="sm"
              onClick={() => void run()}
              disabled={!options.ready || !template || start.isPending}
              aria-busy={start.isPending || undefined}
            >
              <Play />
              Start sandbox
            </Button>
            <Tip>
              {draft.cpu} vCPU, {Number.isInteger(gib) ? gib : gib.toFixed(1)} GiB. Stops by itself when idle.
            </Tip>
          </div>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
      </DoItem>
    </Do>
  )
}

// The sandbox the later steps act on: the one started here in this visit,
// else one that is running, else whatever exists. Read only by the steps
// that need it, so the list is not polled while the rail is elsewhere.
function useMapSandbox(): { id: string; running: boolean; starting: boolean } | null {
  const { sandboxId } = useMapActions()
  const { data } = useSandboxInstances()
  const all = data?.instances ?? []
  const found =
    all.find((i) => i.id === sandboxId) ?? all.find(isSandboxRunning) ?? all[0]
  if (found) return {
    id: found.id,
    running: isSandboxRunning(found),
    starting: sandboxPhase(found) === 'starting',
  }
  return sandboxId ? { id: sandboxId, running: false, starting: true } : null
}

function RunCommand() {
  const a = useMapActions()
  const [command, setCommand] = useState('uname -sr')
  const [busy, setBusy] = useState(false)
  const [output, setOutput] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const sandbox = useMapSandbox()

  if (!sandbox) return <StartSandbox again />
  if (!sandbox.running && !sandbox.starting) return <StartSandbox again />
  if (!sandbox.running) {
    return (
      <Do>
        <DoItem text="Your sandbox is still starting.">
          <Waiting>Getting it ready. The command box opens when it is running.</Waiting>
        </DoItem>
      </Do>
    )
  }

  const run = async () => {
    const line = command.trim() || 'uname -sr'
    setBusy(true)
    setError(null)
    a.listen('s2')
    try {
      const session = await createExecSession(sandbox.id)
      const res = await executeExecSessionCommand(sandbox.id, session, line, { timeoutSeconds: 30 })
      setOutput((res.output ?? '').trim() || `exit ${res.exit_code ?? 0}`)
      a.setSandboxLine(line)
    } catch (err) {
      setError(message(err, 'The command could not be run.'))
    } finally {
      setBusy(false)
    }
  }

  return (
    <Do>
      <DoItem text="Type a command. Try uname -sr or python3 --version.">
        <form
          className="flex items-center gap-2"
          onSubmit={(e) => {
            e.preventDefault()
            if (!busy) void run()
          }}
        >
          <div className="flex h-8 min-w-0 flex-1 items-center gap-2 rounded-md bg-brand-main-800 px-2.5 font-mono text-xs">
            <span aria-hidden className="text-brand-main-400">
              $
            </span>
            <input
              aria-label="Command"
              value={command}
              onChange={(e) => setCommand(e.target.value)}
              spellCheck={false}
              autoCapitalize="off"
              autoCorrect="off"
              className="min-w-0 flex-1 bg-transparent text-brand-main-50 outline-none"
            />
          </div>
          <Button type="submit" size="sm" disabled={busy} aria-busy={busy || undefined}>
            <CornerDownLeft />
            Run
          </Button>
        </form>
        {output !== null && <Code shown={output} />}
        {error && <ErrorNote>{error}</ErrorNote>}
      </DoItem>
    </Do>
  )
}

function OpenTerminal() {
  const a = useMapActions()
  const sandbox = useMapSandbox()
  if (!sandbox) return <StartSandbox again />
  return (
    <Do>
      <DoItem text="Open the terminal. It opens in a new tab, and this one stays on the map.">
        <div>
          <Button asChild variant="ghost" size="sm">
            <a
              href={`/deployments/sandboxes/${encodeURIComponent(sandbox.id)}`}
              target="_blank"
              rel="noopener"
              onClick={() => a.listen('s3')}
            >
              <SquareTerminal />
              Open terminal
            </a>
          </Button>
        </div>
      </DoItem>
      <DoItem text="Try ls, or start python3. Files stay while the sandbox runs." />
    </Do>
  )
}

// ── Build an agent ───────────────────────────────────────────────────────

type TemplateId = 'support' | 'research' | 'assistant'
const TEMPLATES: Record<TemplateId, { label: string; name: string; description: string; prompt: string }> = {
  support: {
    label: 'Support triage',
    name: 'support-triage',
    description: 'Answers customer questions in a friendly, concise tone.',
    prompt:
      'You are a friendly customer support assistant. Answer questions clearly and concisely, keep a warm tone, and ask one clarifying question when a request is ambiguous.',
  },
  research: {
    label: 'Research',
    name: 'research',
    description: 'Investigates topics and returns structured summaries.',
    prompt:
      'You are a thorough research agent. Break a question into sub-topics, reason step by step, and return a structured summary with the key findings and any caveats.',
  },
  assistant: {
    label: 'Assistant',
    name: 'assistant',
    description: 'A sharp general-purpose assistant for everyday work.',
    prompt:
      'You are a sharp, helpful general assistant. Draft, summarize, brainstorm, and plan. Be direct, structure longer answers, and surface tradeoffs instead of hedging.',
  },
}
const TEMPLATE_OPTIONS = (Object.keys(TEMPLATES) as TemplateId[]).map((id) => ({
  id,
  label: TEMPLATES[id].label,
}))

function CreateAgent() {
  const a = useMapActions()
  const createAgent = useCreateAgent()
  const [template, setTemplate] = useState<TemplateId>('support')
  const [name, setName] = useState(TEMPLATES.support.name)
  const [created, setCreated] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const model = a.models.ownModel?.model ?? null

  const pick = (next: TemplateId) => {
    // Keep a name the user typed; follow the template otherwise.
    if (name === TEMPLATES[template].name) setName(TEMPLATES[next].name)
    setTemplate(next)
  }

  const create = async () => {
    if (!model) return
    setError(null)
    const t = TEMPLATES[template]
    try {
      const res = await createAgent.mutateAsync({
        name: name.trim() || t.name,
        model,
        description: t.description,
        systemPrompt: t.prompt,
      })
      if (res.agent?.id) a.noteAgent(res.agent.id)
      a.listen('a1')
      setCreated(true)
    } catch (err) {
      setError(message(err, 'The agent could not be created.'))
    }
  }

  if (created && !error) {
    return (
      <Do>
        <DoItem text="Agent created.">
          <Waiting>Lighting it on the map.</Waiting>
        </DoItem>
      </Do>
    )
  }
  return (
    <Do>
      <DoItem text="Pick a starting point.">
        <Seg value={template} onChange={pick} options={TEMPLATE_OPTIONS} label="Template" />
      </DoItem>
      <DoItem text="Give it a name.">
        <Input
          aria-label="Agent name"
          value={name}
          onChange={(e) => setName(e.target.value.slice(0, 48))}
          spellCheck={false}
        />
      </DoItem>
      <DoItem text="Press Create.">
        <div>
          <Button
            type="button"
            size="sm"
            onClick={() => void create()}
            disabled={!model || createAgent.isPending}
            aria-busy={createAgent.isPending || undefined}
          >
            <Bot />
            Create agent
          </Button>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
      </DoItem>
    </Do>
  )
}

function RunAgent() {
  const a = useMapActions()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const [text, setText] = useState('Order 4411 was charged twice. Can you fix it?')
  const [busy, setBusy] = useState(false)
  const [session, setSession] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const agent = a.agent

  // The same path as the console's own chat: a session, then a streamed
  // turn. The step lights when that turn finishes without an error.
  const run = async () => {
    const input = text.trim()
    if (!agent || !input || !a.orgId) return
    setBusy(true)
    setError(null)
    try {
      const res = await createSession({ tenantId: a.orgId, agentId: agent.id })
      const id = res.session?.id
      if (!id) throw new Error('No session was returned.')
      setSession(id)
      a.listen('a2')
      // startTurn reports streaming errors in the session store rather
      // than rejecting. Give a failed turn a retry instead of leaving
      // the onboarding panel waiting for a milestone that cannot arrive.
      void useAgentSessionStore.getState().startTurn(id, a.orgId, input, queryClient).then(() => {
        const events = useAgentSessionStore.getState().sessions[id]?.events ?? []
        const failure = [...events].reverse().find((event) => event.type === 'session.error' || event.type === 'turn.error')
        if (failure) {
          setSession(null)
          setError(failure.error || 'The agent run failed. Try again, or open the conversation.')
        }
      }).catch((err) => {
        setSession(null)
        setError(message(err, 'The agent could not be run.'))
      })
    } catch (err) {
      setError(message(err, 'The agent could not be started.'))
    } finally {
      setBusy(false)
    }
  }

  if (session) {
    return (
      <Do>
        <DoItem text={`${agent?.name ?? 'Your agent'} is working on it.`}>
          <Waiting>Running. The map lights when the turn finishes.</Waiting>
          <div>
            <Button
              type="button"
              variant="ghost"
              size="sm"
              onClick={() => navigate({ to: '/chat', search: { session, model: undefined } })}
            >
              Open the conversation
            </Button>
          </div>
        </DoItem>
      </Do>
    )
  }
  return (
    <Do>
      <DoItem text="Write a message the way a customer would.">
        <Textarea
          aria-label="Message for your agent"
          value={text}
          onChange={(e) => setText(e.target.value)}
          rows={2}
          className="resize-none text-sm"
        />
      </DoItem>
      <DoItem text="Press Run.">
        <div>
          <Button
            type="button"
            size="sm"
            onClick={() => void run()}
            disabled={busy || !agent || !text.trim()}
            aria-busy={busy || undefined}
          >
            <Play />
            Run agent
          </Button>
        </div>
        {error && <ErrorNote>{error}</ErrorNote>}
      </DoItem>
    </Do>
  )
}

// The webhook checks an HMAC of the exact body. Its signing key is the
// SHA-256 of the secret, in hex, so the example derives that first.
export function webhookScript(url: string, secret: string): string {
  return [
    `SECRET='${secret}'`,
    `BODY='{"ticket":"Where is my order?"}'`,
    `KEY=$(printf '%s' "$SECRET" | openssl dgst -sha256 -r | cut -d' ' -f1)`,
    `SIG=$(printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$KEY" -r | cut -d' ' -f1)`,
    `curl -X POST '${url}' \\`,
    `  -H 'Content-Type: application/json' \\`,
    `  -H "X-Webhook-Signature: sha256=$SIG" \\`,
    `  --data-binary "$BODY"`,
  ].join('\n')
}

function AgentWebhook() {
  const a = useMapActions()
  const createTrigger = useCreateTrigger()
  const [hook, setHook] = useState<{ url: string; secret: string } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const agent = a.agent

  const create = async () => {
    if (!agent) return
    setError(null)
    try {
      const res = await createTrigger.mutateAsync({
        agentId: agent.id,
        name: 'Onboarding webhook',
        triggerType: 'webhook',
      })
      if (!res.webhookUrl || !res.webhookSecret) throw new Error('No webhook was returned.')
      // The server returns a path; the full address is on this gateway.
      const url = /^https?:/.test(res.webhookUrl) ? res.webhookUrl : `${a.base}${res.webhookUrl}`
      setHook({ url, secret: res.webhookSecret })
    } catch (err) {
      setError(message(err, 'The webhook could not be created.'))
    }
  }

  const listen = () => a.listen('a3')
  return (
    <Do>
      <DoItem text="Create the webhook.">
        {hook ? (
          <Tip>Created. Its signing secret is shown once, in the example below.</Tip>
        ) : (
          <div>
            <Button
              type="button"
              size="sm"
              onClick={() => void create()}
              disabled={!agent || createTrigger.isPending}
              aria-busy={createTrigger.isPending || undefined}
            >
              <Webhook />
              Create webhook
            </Button>
          </div>
        )}
        {error && <ErrorNote>{error}</ErrorNote>}
      </DoItem>
      <DoItem text="Copy its URL.">
        {hook ? (
          <KeyValue label="Webhook URL" shown={hook.url} copy={hook.url} onCopied={listen} />
        ) : (
          <Tip>Appears after step 1.</Tip>
        )}
      </DoItem>
      <DoItem text="Send it a signed test call from a terminal:">
        {hook ? (
          <>
            <Code
              shown={webhookScript(hook.url, maskKey(hook.secret))}
              copy={webhookScript(hook.url, hook.secret)}
              secret
              onCopied={listen}
            />
            <Waiting>Waiting for the first call. The step lights when the run it starts has finished.</Waiting>
          </>
        ) : (
          <Tip>Appears after step 1.</Tip>
        )}
      </DoItem>
    </Do>
  )
}

const ACTIONS: Record<string, () => ReactNode> = {
  r1: () => <FirstRequest />,
  r2: () => <FromYourCode />,
  r3: () => <OwnKey />,
  t1: () => <FirstTrace />,
  t2: () => <OpenTrace />,
  t3: () => <ErrorEmail />,
  s1: () => <StartSandbox />,
  s2: () => <RunCommand />,
  s3: () => <OpenTerminal />,
  a1: () => <CreateAgent />,
  a2: () => <RunAgent />,
  a3: () => <AgentWebhook />,
}

// The actions for a step, or nothing for a step this console has no
// actions for (a newer server could name one).
export function StepActions({ stepId }: { stepId: string }) {
  return <>{ACTIONS[stepId]?.() ?? null}</>
}
